package tactical3d

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// LOSFunc reports whether there is an unobstructed 3D line of sight between world points from and to.
//
// It is an alias for func(from, to math3d.Vec3) bool so perception3d.LineOfSight values
// (including perception3d.PhysicsLineOfSight) can be passed directly without a type conversion.
type LOSFunc = func(from, to math3d.Vec3) bool

// DistanceMode selects which spatial metric DistanceTest computes.
type DistanceMode uint8

const (
	// Distance3D measures full 3D Euclidean distance sqrt(dx^2 + dy^2 + dz^2).
	Distance3D DistanceMode = iota
	// DistanceXZ measures horizontal XZ-plane distance sqrt(dx^2 + dz^2), ignoring Y.
	DistanceXZ
	// DistanceVertical measures vertical separation |dy|.
	DistanceVertical
)

// ElevationMode selects how ElevationTest evaluates a candidate's vertical height.
type ElevationMode uint8

const (
	// ElevationRelative measures signed height difference (candidate.Pos.Y - ref.Y).
	// Positive values are higher ground above the reference point.
	ElevationRelative ElevationMode = iota
	// ElevationAbsolute measures the candidate's raw world Y coordinate.
	ElevationAbsolute
	// ElevationAbsDiff measures unsigned vertical distance |candidate.Pos.Y - ref.Y|.
	ElevationAbsDiff
)

// DotMode selects which two unit directions DotTest compares.
type DotMode uint8

const (
	// DotCoverToTarget computes dot(normalize(candidate.Facing), normalize(target - candidate.Pos)).
	// +1 means the cover directly faces and shields against target; -1 means fully exposed.
	DotCoverToTarget DotMode = iota
	// DotFlank computes dot(normalize(candidate.Pos - target), normalize(refDir)).
	// +1 is directly in front of target, 0 is a perpendicular side flank, -1 is behind target.
	DotFlank
	// DotToDirection computes dot(normalize(candidate.Facing), normalize(refDir)).
	DotToDirection
	// DotFromTargetToDir computes dot(normalize(target - candidate.Pos), normalize(refDir)).
	DotFromTargetToDir
	// DotQuerierToCandidate computes dot(normalize(querierDir), normalize(candidate.Pos - querierPos)).
	DotQuerierToCandidate
)

// Candidate is one 3D spatial position evaluated by a Query.
type Candidate struct {
	// Pos is the candidate 3D world position.
	Pos math3d.Vec3
	// Facing is the candidate's unit 3D facing vector (for cover points, points into the cover obstacle).
	Facing math3d.Vec3
	// Up is the candidate's unit 3D surface up vector (defaults to (0, 1, 0)).
	Up math3d.Vec3
	// Height is ai.CoverHalf or ai.CoverFull for cover candidates, or 0 for non-cover candidates.
	Height ai.CoverHeight
	// CoverID is the CoverPoint.ID for cover candidates, or 0 otherwise.
	CoverID uint64
	// CoverIndex is the source index in CoverPointGenerator.Points, or -1 for non-cover candidates.
	CoverIndex int
	// PolyIndex is the static pathfind3d.NavMesh polygon index when generated from or projected onto one, or -1.
	PolyIndex int
	// PolyRef is the pathfind3d.TiledNavMesh polygon reference when generated from or projected onto one.
	PolyRef pathfind3d.NavPolyRef
	// Score is the final composite score computed by Query.
	Score float64

	polyMesh  *pathfind3d.NavMesh
	polyTiled *pathfind3d.TiledNavMesh
}

// Context supplies per-agent 3D runtime state to a Query.
type Context struct {
	// QuerierID identifies the querying agent (used by PointReservations to ignore the agent's own claim).
	QuerierID uint64
	// QuerierPos is the querying agent's 3D world position.
	QuerierPos math3d.Vec3
	// QuerierDir is an optional 3D look/forward direction for the querying agent.
	QuerierDir math3d.Vec3
	// TargetPos is the primary threat, enemy, or objective 3D world position.
	TargetPos math3d.Vec3
	// TargetDir is an optional 3D reference direction (for example, the threat's look vector for flanking).
	TargetDir math3d.Vec3
	// Reservations optionally excludes 3D positions currently reserved by other agents before tests run.
	Reservations *PointReservations
	// Budget optionally caps raycasts and path queries across queries in the current step.
	Budget *ai.QueryBudget
}

func resolveOrigin3D(origin, def ai.QueryOrigin, custom math3d.Vec3, ctx Context) math3d.Vec3 {
	if origin == ai.OriginDefault {
		origin = def
	}
	switch origin {
	case ai.OriginTarget:
		return ctx.TargetPos
	case ai.OriginCustom:
		return custom
	default:
		return ctx.QuerierPos
	}
}

// Generator appends deterministic 3D candidate positions to dst and returns the extended slice.
type Generator interface {
	Generate(ctx Context, dst []Candidate) []Candidate
}

// CoverPointGenerator emits 3D cover candidates from a slice of CoverPoint values while
// preserving each point's full 3D pose (Pos, Facing, Up).
type CoverPointGenerator struct {
	// Points is the source list of 3D cover points.
	Points []CoverPoint
	// Center selects the origin for MaxRadius / MaxVerticalDiff filtering (defaults to ai.OriginQuerier).
	Center ai.QueryOrigin
	// CustomCenter is used when Center is ai.OriginCustom.
	CustomCenter math3d.Vec3
	// MaxRadius restricts candidates to those within 3D Euclidean distance MaxRadius of Center (<= 0 includes all).
	MaxRadius float32
	// MaxVerticalDiff optionally restricts |candidate.Pos.Y - Center.Y| <= MaxVerticalDiff (<= 0 disables).
	MaxVerticalDiff float32
	// MinHeight restricts candidates to cover points with Height >= MinHeight (0 allows any height).
	MinHeight ai.CoverHeight
	// RequiredTag restricts candidates to cover points carrying this tag (or a child tag) when non-empty.
	RequiredTag string
}

// Generate appends matching 3D cover points to dst in deterministic slice order.
func (g *CoverPointGenerator) Generate(ctx Context, dst []Candidate) []Candidate {
	if g == nil || len(g.Points) == 0 {
		return dst
	}
	center := resolveOrigin3D(g.Center, ai.OriginQuerier, g.CustomCenter, ctx)
	useRad := g.MaxRadius > 0 && !math.IsInf(float64(g.MaxRadius), 0)
	maxRadSq := float64(g.MaxRadius) * float64(g.MaxRadius)
	useVert := g.MaxVerticalDiff > 0 && !math.IsInf(float64(g.MaxVerticalDiff), 0)
	maxVert := float64(g.MaxVerticalDiff)
	if (useRad || useVert) && !isFiniteVec3(center) {
		return dst
	}

	for i := range g.Points {
		cp := &g.Points[i]
		if !isFiniteVec3(cp.Pos) {
			continue
		}
		if g.MinHeight != 0 && cp.Height < g.MinHeight {
			continue
		}
		if g.RequiredTag != "" && !cp.HasTag(g.RequiredTag) {
			continue
		}
		if useVert && math.Abs(float64(cp.Pos.Y)-float64(center.Y)) > maxVert {
			continue
		}
		if useRad {
			dx := float64(cp.Pos.X) - float64(center.X)
			dy := float64(cp.Pos.Y) - float64(center.Y)
			dz := float64(cp.Pos.Z) - float64(center.Z)
			if dx*dx+dy*dy+dz*dz > maxRadSq {
				continue
			}
		}
		up := cp.Up
		if up == (math3d.Vec3{}) {
			up = math3d.Vec3UnitY()
		}
		dst = append(dst, Candidate{
			Pos:        cp.Pos,
			Facing:     cp.Facing,
			Up:         up,
			Height:     cp.Height,
			CoverID:    cp.ID,
			CoverIndex: i,
			PolyIndex:  -1,
		})
	}
	return dst
}

// RingGenerator emits 3D candidates arranged on concentric rings (or arcs) in the XZ plane around
// Center, with optional projection onto a pathfind3d.NavMesh or pathfind3d.TiledNavMesh.
type RingGenerator struct {
	// Center selects the ring center (defaults to ai.OriginTarget).
	Center ai.QueryOrigin
	// CustomCenter is used when Center is ai.OriginCustom.
	CustomCenter math3d.Vec3
	// InnerRadius is the innermost ring radius (used directly when OuterRadius <= InnerRadius or Rings <= 1).
	InnerRadius float32
	// OuterRadius is the outermost ring radius.
	OuterRadius float32
	// Rings is the number of concentric rings (values <= 0 default to 1).
	Rings int
	// PointsPerRing is the number of evenly spaced samples per ring (values <= 0 default to 8).
	PointsPerRing int
	// StartAngle is the base azimuth angle in radians in the XZ plane (0 along +X; arcs < 2*pi center on StartAngle).
	StartAngle float32
	// Arc is the angular span in radians; values <= 0 or >= 2*pi generate a full 360-degree ring.
	Arc float32
	// FaceCenter sets each candidate's Facing to the horizontal unit vector pointing toward the ring center.
	FaceCenter bool
	// NavMesh optionally projects each generated ring point onto a static 3D NavMesh, dropping points
	// that do not snap within ProjectionExtent.
	NavMesh *pathfind3d.NavMesh
	// TiledMesh optionally projects each generated ring point onto a TiledNavMesh when NavMesh is nil.
	TiledMesh *pathfind3d.TiledNavMesh
	// NavFilter restricts navmesh projection (zero defaults to pathfind3d.DefaultNavFilter()).
	NavFilter pathfind3d.NavFilter
	// ProjectionExtent sets the 3D half-extents for navmesh snapping (defaults to (0.5, 2.0, 0.5) when zero).
	ProjectionExtent math3d.Vec3
}

// Generate appends concentric 3D ring candidates in deterministic ring-major, angle-minor order.
func (g *RingGenerator) Generate(ctx Context, dst []Candidate) []Candidate {
	if g == nil {
		return dst
	}
	rings := g.Rings
	if rings <= 0 {
		rings = 1
	}
	pts := g.PointsPerRing
	if pts <= 0 {
		pts = 8
	}
	rIn := float64(g.InnerRadius)
	if math.IsNaN(rIn) || math.IsInf(rIn, 0) || rIn < 0 {
		rIn = 0
	}
	rOut := float64(g.OuterRadius)
	if math.IsNaN(rOut) || math.IsInf(rOut, 0) || rOut < rIn {
		rOut = rIn
	}

	center := resolveOrigin3D(g.Center, ai.OriginTarget, g.CustomCenter, ctx)
	if !isFiniteVec3(center) {
		return dst
	}
	fullCircle := !(g.Arc > 0) || float64(g.Arc) >= 2*math.Pi-1e-6 || math.IsInf(float64(g.Arc), 0)
	baseAng := float64(g.StartAngle)
	if math.IsNaN(baseAng) || math.IsInf(baseAng, 0) {
		baseAng = 0
	}
	arc := float64(g.Arc)

	projectStatic := g.NavMesh != nil
	projectTiled := !projectStatic && g.TiledMesh != nil
	var filter pathfind3d.NavFilter
	var extent math3d.Vec3
	if projectStatic || projectTiled {
		filter = effectiveFilter(g.NavFilter)
		extent = defaultProjectionExtent(g.ProjectionExtent, 0.5)
	}

	for ri := range rings {
		var rad float64
		if rings == 1 {
			rad = rOut
		} else {
			rad = rIn + (rOut-rIn)*float64(ri)/float64(rings-1)
		}
		for pi := range pts {
			var ang float64
			if fullCircle {
				ang = baseAng + 2*math.Pi*float64(pi)/float64(pts)
			} else if pts == 1 {
				ang = baseAng
			} else {
				ang = baseAng - arc*0.5 + arc*float64(pi)/float64(pts-1)
			}
			sn, cs := math.Sincos(ang)
			pos := math3d.Vec3{
				X: float32(float64(center.X) + cs*rad),
				Y: center.Y,
				Z: float32(float64(center.Z) + sn*rad),
			}
			polyIdx := -1
			var polyRef pathfind3d.NavPolyRef
			up := math3d.Vec3UnitY()
			var polyMesh *pathfind3d.NavMesh
			var polyTiled *pathfind3d.TiledNavMesh
			if projectStatic {
				pt, idx, ok := g.NavMesh.NearestPointWithFilter(pos, extent, filter)
				if !ok {
					continue
				}
				pos = pt
				polyIdx = idx
				polyMesh = g.NavMesh
				if idx >= 0 && idx < len(g.NavMesh.Polys) {
					up = g.NavMesh.Polys[idx].Normal
				}
			} else if projectTiled {
				pt, ref, ok := g.TiledMesh.NearestPointWithFilter(pos, extent, filter)
				if !ok {
					continue
				}
				pos = pt
				polyRef = ref
				polyTiled = g.TiledMesh
				if n, hasN := g.TiledMesh.PolygonNormal(ref); hasN {
					up = n
				}
			}

			var facing math3d.Vec3
			if g.FaceCenter && rad > 0 {
				facing = math3d.Vec3{X: float32(-cs), Y: 0, Z: float32(-sn)}
			}
			dst = append(dst, Candidate{
				Pos:        pos,
				Facing:     facing,
				Up:         up,
				CoverIndex: -1,
				PolyIndex:  polyIdx,
				PolyRef:    polyRef,
				polyMesh:   polyMesh,
				polyTiled:  polyTiled,
			})
		}
	}
	return dst
}

// GridGenerator emits 3D candidates on a regular XZ grid around Center, optionally projecting each
// sample onto a static pathfind3d.NavMesh or pathfind3d.TiledNavMesh.
//
// When ProjectAllFloors is true and a navmesh is provided, every stacked walkable floor at each
// (X, Z) within ProjectionExtent.Y emits an independent 3D candidate in ascending Y order.
type GridGenerator struct {
	// Center selects the grid sampling center (defaults to ai.OriginQuerier).
	Center ai.QueryOrigin
	// CustomCenter is used when Center is ai.OriginCustom.
	CustomCenter math3d.Vec3
	// HalfExtentX and HalfExtentZ define the half-width along X and half-depth along Z around Center.
	HalfExtentX float32
	HalfExtentZ float32
	// Spacing is the horizontal world distance between grid samples (defaults to 1.0 when <= 0).
	Spacing float32
	// NavMesh optionally projects samples onto a static 3D NavMesh.
	NavMesh *pathfind3d.NavMesh
	// TiledMesh optionally projects samples onto a TiledNavMesh when NavMesh is nil.
	TiledMesh *pathfind3d.TiledNavMesh
	// NavFilter restricts navmesh projection (zero defaults to pathfind3d.DefaultNavFilter()).
	NavFilter pathfind3d.NavFilter
	// ProjectionExtent sets the 3D half-extents for navmesh snapping (defaults to (Spacing*0.5, 2.0, Spacing*0.5)).
	ProjectionExtent math3d.Vec3
	// ProjectAllFloors, when true with NavMesh or TiledMesh set, emits one candidate per stacked
	// walkable floor containing (X, Z) within vertical range ProjectionExtent.Y (unbounded vertically when Y <= 0).
	ProjectAllFloors bool

	polyRefsBuf []pathfind3d.NavPolyRef
	floorHits   []gridFloorHit
}

type gridFloorHit struct {
	y       float32
	polyIdx int
	polyRef pathfind3d.NavPolyRef
	up      math3d.Vec3
}

// Generate appends 3D grid candidates in deterministic Z-major, X-minor, ascending-Y order.
func (g *GridGenerator) Generate(ctx Context, dst []Candidate) []Candidate {
	if g == nil {
		return dst
	}
	spacing := g.Spacing
	if !(spacing > 0) || math.IsInf(float64(spacing), 0) {
		spacing = 1
	}
	hx := float64(g.HalfExtentX)
	hz := float64(g.HalfExtentZ)
	if math.IsNaN(hx) || math.IsInf(hx, 0) || hx < 0 {
		hx = 0
	}
	if math.IsNaN(hz) || math.IsInf(hz, 0) || hz < 0 {
		hz = 0
	}

	center := resolveOrigin3D(g.Center, ai.OriginQuerier, g.CustomCenter, ctx)
	if !isFiniteVec3(center) {
		return dst
	}
	sp := float64(spacing)
	nx := int(math.Floor(hx/sp + 1e-6))
	nz := int(math.Floor(hz/sp + 1e-6))

	projectStatic := g.NavMesh != nil
	projectTiled := !projectStatic && g.TiledMesh != nil
	filter := effectiveFilter(g.NavFilter)
	extent := defaultProjectionExtent(g.ProjectionExtent, spacing*0.5)

	for iz := -nz; iz <= nz; iz++ {
		z := float32(float64(center.Z) + float64(iz)*sp)
		for ix := -nx; ix <= nx; ix++ {
			x := float32(float64(center.X) + float64(ix)*sp)
			if !projectStatic && !projectTiled {
				dst = append(dst, Candidate{
					Pos:        math3d.Vec3{X: x, Y: center.Y, Z: z},
					Up:         math3d.Vec3UnitY(),
					CoverIndex: -1,
					PolyIndex:  -1,
				})
				continue
			}

			if !g.ProjectAllFloors {
				probe := math3d.Vec3{X: x, Y: center.Y, Z: z}
				if projectStatic {
					pt, idx, ok := g.NavMesh.NearestPointWithFilter(probe, extent, filter)
					if !ok {
						continue
					}
					up := math3d.Vec3UnitY()
					if idx >= 0 && idx < len(g.NavMesh.Polys) {
						up = g.NavMesh.Polys[idx].Normal
					}
					dst = append(dst, Candidate{
						Pos:        pt,
						Up:         up,
						CoverIndex: -1,
						PolyIndex:  idx,
						polyMesh:   g.NavMesh,
					})
				} else {
					pt, ref, ok := g.TiledMesh.NearestPointWithFilter(probe, extent, filter)
					if !ok {
						continue
					}
					up := math3d.Vec3UnitY()
					if n, hasN := g.TiledMesh.PolygonNormal(ref); hasN {
						up = n
					}
					dst = append(dst, Candidate{
						Pos:        pt,
						Up:         up,
						CoverIndex: -1,
						PolyIndex:  -1,
						PolyRef:    ref,
						polyTiled:  g.TiledMesh,
					})
				}
				continue
			}

			// ProjectAllFloors mode: collect every stacked walkable polygon covering (x, z).
			g.floorHits = g.floorHits[:0]
			useVert := g.ProjectionExtent.Y > 0 && !math.IsInf(float64(g.ProjectionExtent.Y), 0)
			maxVert := float64(g.ProjectionExtent.Y)

			if projectStatic {
				for pi := range g.NavMesh.Polys {
					p := &g.NavMesh.Polys[pi]
					if !filter.Allows(p.Area, p.Flags) || !p.ContainsXZ(x, z) {
						continue
					}
					y := p.HeightAt(x, z)
					if useVert && math.Abs(float64(y)-float64(center.Y)) > maxVert {
						continue
					}
					g.floorHits = append(g.floorHits, gridFloorHit{
						y:       y,
						polyIdx: pi,
						up:      p.Normal,
					})
				}
			} else {
				tc := g.TiledMesh.TileCoordAt(math3d.Vec3{X: x, Y: center.Y, Z: z})
				for dx := int32(-1); dx <= 1; dx++ {
					for dz := int32(-1); dz <= 1; dz++ {
						cc := world3d.ChunkCoord{X: tc.X + dx, Z: tc.Z + dz}
						if !g.TiledMesh.HasTile(cc) {
							continue
						}
						b := g.TiledMesh.TileBounds(cc)
						const pad = 1e-3
						if x < b.Min.X-pad || x > b.Max.X+pad || z < b.Min.Z-pad || z > b.Max.Z+pad {
							continue
						}
						g.polyRefsBuf = g.TiledMesh.AppendTilePolygonRefs(g.polyRefsBuf[:0], cc)
						for _, ref := range g.polyRefsBuf {
							if !filter.Allows(g.TiledMesh.PolygonArea(ref), g.TiledMesh.PolygonFlags(ref)) {
								continue
							}
							if !g.TiledMesh.PolygonContainsXZ(ref, x, z) {
								continue
							}
							y, ok := g.TiledMesh.PolygonHeightAt(ref, x, z)
							if !ok {
								continue
							}
							if useVert && math.Abs(float64(y)-float64(center.Y)) > maxVert {
								continue
							}
							up := math3d.Vec3UnitY()
							if n, hasN := g.TiledMesh.PolygonNormal(ref); hasN {
								up = n
							}
							g.floorHits = append(g.floorHits, gridFloorHit{
								y:       y,
								polyIdx: -1,
								polyRef: ref,
								up:      up,
							})
						}
					}
				}
			}

			if len(g.floorHits) == 0 {
				continue
			}
			// Sort hits by ascending Y and deduplicate coplanar shared-edge hits.
			for i := 1; i < len(g.floorHits); i++ {
				v := g.floorHits[i]
				j := i - 1
				for j >= 0 && g.floorHits[j].y > v.y {
					g.floorHits[j+1] = g.floorHits[j]
					j--
				}
				g.floorHits[j+1] = v
			}
			prevY := float32(math.Inf(-1))
			for _, h := range g.floorHits {
				if h.y-prevY <= 1e-3 {
					continue
				}
				prevY = h.y
				var pm *pathfind3d.NavMesh
				var pt *pathfind3d.TiledNavMesh
				if projectStatic {
					pm = g.NavMesh
				} else {
					pt = g.TiledMesh
				}
				dst = append(dst, Candidate{
					Pos:        math3d.Vec3{X: x, Y: h.y, Z: z},
					Up:         h.up,
					CoverIndex: -1,
					PolyIndex:  h.polyIdx,
					PolyRef:    h.polyRef,
					polyMesh:   pm,
					polyTiled:  pt,
				})
			}
		}
	}
	return dst
}

// NavMesh3DGenerator emits deterministic 3D sample points lying directly on a pathfind3d.NavMesh
// or pathfind3d.TiledNavMesh, preserving vertically stacked floors.
//
// When Spacing <= 0, it emits each matching polygon's 3D centroid. When Spacing > 0, it samples
// aligned XZ grid points inside every matching polygon at exact surface height HeightAt(x, z),
// deduplicating coplanar shared-edge hits while keeping stacked floors distinct.
type NavMesh3DGenerator struct {
	// NavMesh is a static 3D navigation mesh to sample.
	NavMesh *pathfind3d.NavMesh
	// TiledMesh is a tiled 3D navigation mesh to sample when NavMesh is nil.
	TiledMesh *pathfind3d.TiledNavMesh
	// Filter restricts sampled polygons (zero defaults to pathfind3d.DefaultNavFilter()).
	Filter pathfind3d.NavFilter
	// Center selects the origin for MaxRadius filtering (defaults to ai.OriginQuerier).
	Center ai.QueryOrigin
	// CustomCenter is used when Center is ai.OriginCustom.
	CustomCenter math3d.Vec3
	// MaxRadius restricts samples to within 3D Euclidean distance MaxRadius of Center (<= 0 samples whole mesh).
	MaxRadius float32
	// Spacing sets the horizontal grid spacing inside polygons (<= 0 emits polygon centroids).
	Spacing float32

	tileCoordsBuf []world3d.ChunkCoord
	polyRefsBuf   []pathfind3d.NavPolyRef
	gridHits      []navGridHit
}

type navGridHit struct {
	ix, iz  int
	x, y, z float32
	polyIdx int
	polyRef pathfind3d.NavPolyRef
	up      math3d.Vec3
}

// Generate appends 3D NavMesh sample candidates in deterministic order with zero heap allocations after warm-up.
func (g *NavMesh3DGenerator) Generate(ctx Context, dst []Candidate) []Candidate {
	if g == nil || (g.NavMesh == nil && g.TiledMesh == nil) {
		return dst
	}
	center := resolveOrigin3D(g.Center, ai.OriginQuerier, g.CustomCenter, ctx)
	filter := effectiveFilter(g.Filter)
	useRad := g.MaxRadius > 0 && !math.IsInf(float64(g.MaxRadius), 0)
	if useRad && !isFiniteVec3(center) {
		return dst
	}
	maxRad := float64(g.MaxRadius)
	maxRadSq := maxRad * maxRad
	useGrid := g.Spacing > 0 && !math.IsInf(float64(g.Spacing), 0)

	if !useGrid {
		if g.NavMesh != nil {
			for i := range g.NavMesh.Polys {
				p := &g.NavMesh.Polys[i]
				if !filter.Allows(p.Area, p.Flags) {
					continue
				}
				if useRad && dist3DSq64(center, p.Center) > maxRadSq {
					continue
				}
				dst = append(dst, Candidate{
					Pos:        p.Center,
					Up:         p.Normal,
					CoverIndex: -1,
					PolyIndex:  i,
					polyMesh:   g.NavMesh,
				})
			}
			return dst
		}
		g.tileCoordsBuf = g.TiledMesh.AppendTileCoords(g.tileCoordsBuf[:0])
		for _, c := range g.tileCoordsBuf {
			if useRad && !aabbIntersectsSphere(g.TiledMesh.TileBounds(c), center, maxRad) {
				continue
			}
			g.polyRefsBuf = g.TiledMesh.AppendTilePolygonRefs(g.polyRefsBuf[:0], c)
			for _, ref := range g.polyRefsBuf {
				if !filter.Allows(g.TiledMesh.PolygonArea(ref), g.TiledMesh.PolygonFlags(ref)) {
					continue
				}
				pt, ok := g.TiledMesh.PolygonCenter(ref)
				if !ok {
					continue
				}
				if useRad && dist3DSq64(center, pt) > maxRadSq {
					continue
				}
				up := math3d.Vec3UnitY()
				if n, hasN := g.TiledMesh.PolygonNormal(ref); hasN {
					up = n
				}
				dst = append(dst, Candidate{
					Pos:        pt,
					Up:         up,
					CoverIndex: -1,
					PolyIndex:  -1,
					PolyRef:    ref,
					polyTiled:  g.TiledMesh,
				})
			}
		}
		return dst
	}

	sp := float64(g.Spacing)
	g.gridHits = g.gridHits[:0]

	samplePoly := func(bounds math3d.AABB, contains func(x, z float32) bool, heightAt func(x, z float32) (float32, bool), polyIdx int, polyRef pathfind3d.NavPolyRef, up math3d.Vec3) {
		minX, maxX := float64(bounds.Min.X), float64(bounds.Max.X)
		minZ, maxZ := float64(bounds.Min.Z), float64(bounds.Max.Z)
		if useRad {
			if !aabbIntersectsSphere(bounds, center, maxRad) {
				return
			}
			minX = max(minX, float64(center.X)-maxRad)
			maxX = min(maxX, float64(center.X)+maxRad)
			minZ = max(minZ, float64(center.Z)-maxRad)
			maxZ = min(maxZ, float64(center.Z)+maxRad)
		}
		if minX > maxX || minZ > maxZ {
			return
		}
		ix0 := int(math.Ceil(minX/sp - 1e-9))
		ix1 := int(math.Floor(maxX/sp + 1e-9))
		iz0 := int(math.Ceil(minZ/sp - 1e-9))
		iz1 := int(math.Floor(maxZ/sp + 1e-9))
		for iz := iz0; iz <= iz1; iz++ {
			pz := float32(float64(iz) * sp)
			for ix := ix0; ix <= ix1; ix++ {
				px := float32(float64(ix) * sp)
				if !contains(px, pz) {
					continue
				}
				py, ok := heightAt(px, pz)
				if !ok {
					continue
				}
				pt := math3d.Vec3{X: px, Y: py, Z: pz}
				if useRad && dist3DSq64(center, pt) > maxRadSq {
					continue
				}
				g.gridHits = append(g.gridHits, navGridHit{
					ix:      ix,
					iz:      iz,
					x:       px,
					y:       py,
					z:       pz,
					polyIdx: polyIdx,
					polyRef: polyRef,
					up:      up,
				})
			}
		}
	}

	if g.NavMesh != nil {
		for i := range g.NavMesh.Polys {
			p := &g.NavMesh.Polys[i]
			if !filter.Allows(p.Area, p.Flags) {
				continue
			}
			samplePoly(
				p.Bounds,
				p.ContainsXZ,
				func(x, z float32) (float32, bool) { return p.HeightAt(x, z), true },
				i,
				pathfind3d.NavPolyRef{},
				p.Normal,
			)
		}
	} else {
		g.tileCoordsBuf = g.TiledMesh.AppendTileCoords(g.tileCoordsBuf[:0])
		for _, c := range g.tileCoordsBuf {
			if useRad && !aabbIntersectsSphere(g.TiledMesh.TileBounds(c), center, maxRad) {
				continue
			}
			g.polyRefsBuf = g.TiledMesh.AppendTilePolygonRefs(g.polyRefsBuf[:0], c)
			for _, ref := range g.polyRefsBuf {
				if !filter.Allows(g.TiledMesh.PolygonArea(ref), g.TiledMesh.PolygonFlags(ref)) {
					continue
				}
				bounds, ok := g.TiledMesh.PolygonBounds(ref)
				if !ok {
					continue
				}
				up := math3d.Vec3UnitY()
				if n, hasN := g.TiledMesh.PolygonNormal(ref); hasN {
					up = n
				}
				r := ref
				samplePoly(
					bounds,
					func(x, z float32) bool { return g.TiledMesh.PolygonContainsXZ(r, x, z) },
					func(x, z float32) (float32, bool) { return g.TiledMesh.PolygonHeightAt(r, x, z) },
					-1,
					ref,
					up,
				)
			}
		}
	}

	if len(g.gridHits) == 0 {
		return dst
	}
	sortNavGridHits(g.gridHits)
	for i := range g.gridHits {
		h := &g.gridHits[i]
		if i > 0 {
			prev := &g.gridHits[i-1]
			if h.ix == prev.ix && h.iz == prev.iz && math.Abs(float64(h.y-prev.y)) <= 1e-3 {
				continue
			}
		}
		var pm *pathfind3d.NavMesh
		var pt *pathfind3d.TiledNavMesh
		if g.NavMesh != nil {
			pm = g.NavMesh
		} else {
			pt = g.TiledMesh
		}
		dst = append(dst, Candidate{
			Pos:        math3d.Vec3{X: h.x, Y: h.y, Z: h.z},
			Up:         h.up,
			CoverIndex: -1,
			PolyIndex:  h.polyIdx,
			PolyRef:    h.polyRef,
			polyMesh:   pm,
			polyTiled:  pt,
		})
	}
	return dst
}

// Test filters and/or scores 3D candidates inside a Query.
type Test interface {
	isBudgeted() bool
	runTest(q *Query, ctx Context)
	stepTest(q *Query, ctx Context, budget *ai.QueryBudget) (done bool)
}

// DistanceTest measures 3D, horizontal XZ, or vertical distance from each candidate to a reference point.
type DistanceTest struct {
	// To selects the reference position (defaults to ai.OriginQuerier).
	To ai.QueryOrigin
	// CustomPos is used when To is ai.OriginCustom.
	CustomPos math3d.Vec3
	// Mode selects Distance3D (default), DistanceXZ, or DistanceVertical.
	Mode DistanceMode
	// Purpose selects filtering, scoring, or both (defaults to ai.TestFilterAndScore).
	Purpose ai.TestPurpose
	// Filter optionally restricts acceptable distances (e.g. ai.Between(4, 25)).
	Filter ai.FloatRange
	// NormMin and NormMax optionally specify fixed normalization bounds.
	// When NormMax <= NormMin, values normalize dynamically across surviving candidates.
	NormMin, NormMax float64
	// Weight scales the normalized [0, 1] score contribution.
	Weight float64
	// Invert flips the normalized score (1 - norm) so shorter distances score higher.
	Invert bool
}

func (t *DistanceTest) isBudgeted() bool { return false }

func (t *DistanceTest) runTest(q *Query, ctx Context) {
	if t == nil {
		return
	}
	ref := resolveOrigin3D(t.To, ai.OriginQuerier, t.CustomPos, ctx)
	q.evalContinuous(t.Purpose, t.Filter, t.NormMin, t.NormMax, t.Weight, t.Invert, func(c *Candidate) (float64, bool) {
		switch t.Mode {
		case DistanceXZ:
			return math.Hypot(float64(c.Pos.X)-float64(ref.X), float64(c.Pos.Z)-float64(ref.Z)), true
		case DistanceVertical:
			return math.Abs(float64(c.Pos.Y) - float64(ref.Y)), true
		default:
			return dist3D64(c.Pos, ref), true
		}
	})
}

func (t *DistanceTest) stepTest(q *Query, ctx Context, _ *ai.QueryBudget) bool {
	t.runTest(q, ctx)
	return true
}

// ElevationTest filters and/or scores candidates by their 3D vertical height relative to a
// reference point (default ai.OriginTarget) or in absolute world Y.
type ElevationTest struct {
	// Mode selects ElevationRelative (default: candidate.Pos.Y - ref.Y), ElevationAbsolute, or ElevationAbsDiff.
	Mode ElevationMode
	// RelativeTo selects the reference point for ElevationRelative and ElevationAbsDiff (defaults to ai.OriginTarget).
	RelativeTo ai.QueryOrigin
	// CustomPos is used when RelativeTo is ai.OriginCustom.
	CustomPos math3d.Vec3
	// Purpose selects filtering, scoring, or both (defaults to ai.TestFilterAndScore).
	Purpose ai.TestPurpose
	// Filter optionally restricts acceptable elevation values (e.g. ai.AtLeast(2.0) for high ground).
	Filter ai.FloatRange
	// NormMin and NormMax optionally specify fixed normalization bounds.
	NormMin, NormMax float64
	// Weight scales the normalized [0, 1] score contribution.
	Weight float64
	// Invert flips the normalized score (1 - norm) so lower values score higher.
	Invert bool
}

func (t *ElevationTest) isBudgeted() bool { return false }

func (t *ElevationTest) runTest(q *Query, ctx Context) {
	if t == nil {
		return
	}
	ref := resolveOrigin3D(t.RelativeTo, ai.OriginTarget, t.CustomPos, ctx)
	q.evalContinuous(t.Purpose, t.Filter, t.NormMin, t.NormMax, t.Weight, t.Invert, func(c *Candidate) (float64, bool) {
		switch t.Mode {
		case ElevationAbsolute:
			return float64(c.Pos.Y), true
		case ElevationAbsDiff:
			return math.Abs(float64(c.Pos.Y) - float64(ref.Y)), true
		default: // ElevationRelative
			return float64(c.Pos.Y) - float64(ref.Y), true
		}
	})
}

func (t *ElevationTest) stepTest(q *Query, ctx Context, _ *ai.QueryBudget) bool {
	t.runTest(q, ctx)
	return true
}

// DotTest measures the dot product in [-1, 1] (or [0, 1] when Absolute is true) between two
// normalized 3D (or horizontal XZ) directions.
type DotTest struct {
	// Mode selects which two vectors are compared (defaults to DotCoverToTarget).
	Mode DotMode
	// Target selects the reference point for DotCoverToTarget, DotFlank, and DotFromTargetToDir (defaults to ai.OriginTarget).
	Target ai.QueryOrigin
	// CustomTarget is used when Target is ai.OriginCustom.
	CustomTarget math3d.Vec3
	// ReferenceDir overrides ctx.TargetDir (or ctx.QuerierDir for DotQuerierToCandidate) when non-zero.
	ReferenceDir math3d.Vec3
	// HorizontalOnly projects both vectors onto the horizontal XZ plane before normalizing.
	HorizontalOnly bool
	// Absolute evaluates |dot| in [0, 1] instead of signed dot in [-1, 1] (useful for symmetric side flanks).
	Absolute bool
	// Purpose selects filtering, scoring, or both (defaults to ai.TestFilterAndScore).
	Purpose ai.TestPurpose
	// Filter optionally restricts acceptable dot products (e.g. ai.AtLeast(0.5) for cover facing within 60 degrees).
	Filter ai.FloatRange
	// NormMin and NormMax optionally specify fixed normalization bounds.
	NormMin, NormMax float64
	// Weight scales the normalized [0, 1] score contribution.
	Weight float64
	// Invert flips the normalized score (1 - norm).
	Invert bool
}

func (t *DotTest) isBudgeted() bool { return false }

func (t *DotTest) runTest(q *Query, ctx Context) {
	if t == nil {
		return
	}
	target := resolveOrigin3D(t.Target, ai.OriginTarget, t.CustomTarget, ctx)
	refDir := t.ReferenceDir
	if refDir == (math3d.Vec3{}) {
		if t.Mode == DotQuerierToCandidate {
			refDir = ctx.QuerierDir
		} else {
			refDir = ctx.TargetDir
		}
	}
	refNorm, refOK := normalizeVec3(refDir, t.HorizontalOnly)

	q.evalContinuous(t.Purpose, t.Filter, t.NormMin, t.NormMax, t.Weight, t.Invert, func(c *Candidate) (float64, bool) {
		var a, b math3d.Vec3
		var aOK, bOK bool
		switch t.Mode {
		case DotFlank:
			a, aOK = normalizeVec3(c.Pos.Sub(target), t.HorizontalOnly)
			b, bOK = refNorm, refOK
		case DotToDirection:
			a, aOK = normalizeVec3(c.Facing, t.HorizontalOnly)
			b, bOK = refNorm, refOK
		case DotFromTargetToDir:
			a, aOK = normalizeVec3(target.Sub(c.Pos), t.HorizontalOnly)
			b, bOK = refNorm, refOK
		case DotQuerierToCandidate:
			a, aOK = refNorm, refOK
			b, bOK = normalizeVec3(c.Pos.Sub(ctx.QuerierPos), t.HorizontalOnly)
		default: // DotCoverToTarget
			a, aOK = normalizeVec3(c.Facing, t.HorizontalOnly)
			b, bOK = normalizeVec3(target.Sub(c.Pos), t.HorizontalOnly)
		}
		if !aOK || !bOK {
			return 0, false
		}
		d := float64(a.X)*float64(b.X) + float64(a.Y)*float64(b.Y) + float64(a.Z)*float64(b.Z)
		d = min(max(d, -1), 1)
		if t.Absolute && d < 0 {
			d = -d
		}
		return d, true
	})
}

func (t *DotTest) stepTest(q *Query, ctx Context, _ *ai.QueryBudget) bool {
	t.runTest(q, ctx)
	return true
}

// LOSTest evaluates 3D line of sight between each candidate and a target via a game-supplied
// callback (compatible with perception3d.LineOfSight / perception3d.PhysicsLineOfSight).
//
// Each evaluation consumes one raycast from the active ai.QueryBudget (when non-nil).
type LOSTest struct {
	// LOS reports whether there is unobstructed 3D line of sight from from to to.
	// If nil, every candidate is treated as having clear line of sight.
	LOS LOSFunc
	// Target selects the other endpoint of the line-of-sight check (defaults to ai.OriginTarget).
	Target ai.QueryOrigin
	// CustomTarget is used when Target is ai.OriginCustom.
	CustomTarget math3d.Vec3
	// CandidateOffset is added to each candidate's Pos before casting (e.g. eye/crouch height along +Y).
	CandidateOffset math3d.Vec3
	// TargetOffset is added to the target position before casting (e.g. target chest/eye height along +Y).
	TargetOffset math3d.Vec3
	// FromTarget reverses the ray direction to LOS(target+TargetOffset, candidate+CandidateOffset).
	FromTarget bool
	// WantClear selects whether unobstructed sight (true, e.g. firing spot) or blocked sight
	// (false, e.g. hidden cover) passes the filter and earns Weight.
	WantClear bool
	// Purpose selects filtering, scoring, or both (defaults to ai.TestFilterAndScore).
	Purpose ai.TestPurpose
	// Weight scales the score contribution (1 when LOS matches WantClear, 0 otherwise).
	Weight float64
}

func (t *LOSTest) isBudgeted() bool { return true }

func (t *LOSTest) runTest(q *Query, ctx Context) {
	if t == nil {
		return
	}
	target := resolveOrigin3D(t.Target, ai.OriginTarget, t.CustomTarget, ctx).Add(t.TargetOffset)
	doFilter := t.Purpose != ai.TestScoreOnly
	doScore := t.Purpose != ai.TestFilterOnly && t.Weight != 0 && !math.IsNaN(t.Weight) && !math.IsInf(t.Weight, 0)

	writeIdx := 0
	for i := range q.order {
		ci := q.order[i]
		c := &q.candidates[ci]
		if !ctx.Budget.TryConsumeRaycast() {
			q.lastStats.BudgetExhausted = true
			if doFilter {
				break
			}
			q.order[writeIdx] = ci
			writeIdx++
			continue
		}
		q.lastStats.RaycastsUsed++
		clearLOS := t.evalOne(c.Pos, target)
		matched := clearLOS == t.WantClear
		if doFilter && !matched {
			continue
		}
		if doScore && matched {
			c.Score += t.Weight
		}
		q.order[writeIdx] = ci
		writeIdx++
	}
	q.order = q.order[:writeIdx]
}

func (t *LOSTest) stepTest(q *Query, ctx Context, budget *ai.QueryBudget) bool {
	if t == nil {
		return true
	}
	target := resolveOrigin3D(t.Target, ai.OriginTarget, t.CustomTarget, ctx).Add(t.TargetOffset)
	doFilter := t.Purpose != ai.TestScoreOnly
	doScore := t.Purpose != ai.TestFilterOnly && t.Weight != 0 && !math.IsNaN(t.Weight) && !math.IsInf(t.Weight, 0)

	n := len(q.order)
	if !q.stepActive {
		q.ensureEvalScratch(n)
		q.stepCursor = 0
		q.stepActive = true
	}

	for q.stepCursor < n {
		if !budget.TryConsumeRaycast() {
			q.lastStats.BudgetExhausted = true
			return false
		}
		i := q.stepCursor
		ci := q.order[i]
		c := &q.candidates[ci]
		q.lastStats.RaycastsUsed++
		clearLOS := t.evalOne(c.Pos, target)
		matched := clearLOS == t.WantClear
		q.validMask[i] = !doFilter || matched
		if doScore && matched {
			c.Score += t.Weight
		}
		q.stepCursor++
	}

	writeIdx := 0
	for i := range n {
		if !q.validMask[i] {
			continue
		}
		q.order[writeIdx] = q.order[i]
		writeIdx++
	}
	q.order = q.order[:writeIdx]
	q.stepActive = false
	q.stepCursor = 0
	return true
}

func (t *LOSTest) evalOne(candPos, target math3d.Vec3) bool {
	if t.LOS == nil {
		return true
	}
	p := candPos.Add(t.CandidateOffset)
	if t.FromTarget {
		return t.LOS(target, p)
	}
	return t.LOS(p, target)
}

// PathDistanceTest measures 3D path travel cost from a starting position to each candidate using
// a custom PathCost callback, a static pathfind3d.NavMesh, or a pathfind3d.TiledNavMesh with
// NavFilter support.
//
// Each path lookup consumes one path query from the active ai.QueryBudget (when non-nil).
type PathDistanceTest struct {
	// From selects the path start point (defaults to ai.OriginQuerier).
	From ai.QueryOrigin
	// CustomFrom is used when From is ai.OriginCustom.
	CustomFrom math3d.Vec3
	// Reverse swaps start and goal to measure path distance from candidate.Pos to From
	// (useful with one-way drop-down off-mesh links).
	Reverse bool
	// PathCost optionally computes path distance directly via a game-supplied callback.
	// When non-nil, it takes precedence over NavMesh and TiledMesh.
	PathCost func(from, to math3d.Vec3) (cost float64, ok bool)
	// NavMesh computes zero-allocation 3D funnel-smoothed path length when PathCost is nil.
	NavMesh *pathfind3d.NavMesh
	// TiledMesh computes zero-allocation tiled 3D path length when PathCost and NavMesh are nil.
	TiledMesh *pathfind3d.TiledNavMesh
	// NavFilter restricts polygon traversal for NavMesh / TiledMesh (zero defaults to pathfind3d.DefaultNavFilter()).
	NavFilter pathfind3d.NavFilter
	// Purpose selects filtering, scoring, or both (defaults to ai.TestFilterAndScore).
	Purpose ai.TestPurpose
	// Filter optionally restricts acceptable path lengths.
	Filter ai.FloatRange
	// NormMin and NormMax optionally specify fixed normalization bounds.
	NormMin, NormMax float64
	// Weight scales the normalized [0, 1] score contribution.
	Weight float64
	// Invert flips the normalized score (1 - norm) so shorter paths score higher.
	Invert bool
}

func (t *PathDistanceTest) isBudgeted() bool { return true }

func (t *PathDistanceTest) evalOne(q *Query, from, candPos math3d.Vec3, filter pathfind3d.NavFilter) (float64, bool) {
	a, b := from, candPos
	if t.Reverse {
		a, b = candPos, from
	}
	switch {
	case t.PathCost != nil:
		return t.PathCost(a, b)
	case t.NavMesh != nil:
		if q.navQuery == nil {
			q.navQuery = pathfind3d.NewNavMeshQuery(t.NavMesh)
		} else if q.navQuery.Mesh() != t.NavMesh {
			q.navQuery.SetMesh(t.NavMesh)
		}
		path, ok := q.navQuery.FindPathWithFilterInto(q.pathBuf[:0], a, b, filter)
		if !ok {
			return 0, false
		}
		q.pathBuf = path
		return polylineLength3D(path), true
	case t.TiledMesh != nil:
		if q.tiledQuery == nil {
			q.tiledQuery = pathfind3d.NewTiledNavMeshQuery(t.TiledMesh)
		} else if q.tiledQuery.Mesh() != t.TiledMesh {
			q.tiledQuery.SetMesh(t.TiledMesh)
		}
		path, ok := q.tiledQuery.FindPathWithFilterInto(q.pathBuf[:0], a, b, filter)
		if !ok {
			return 0, false
		}
		q.pathBuf = path
		return polylineLength3D(path), true
	default:
		return dist3D64(a, b), true
	}
}

func (t *PathDistanceTest) runTest(q *Query, ctx Context) {
	if t == nil {
		return
	}
	from := resolveOrigin3D(t.From, ai.OriginQuerier, t.CustomFrom, ctx)
	filter := effectiveFilter(t.NavFilter)
	doFilter := t.Purpose != ai.TestScoreOnly
	doScore := t.Purpose != ai.TestFilterOnly && t.Weight != 0 && !math.IsNaN(t.Weight) && !math.IsInf(t.Weight, 0)

	n := len(q.order)
	q.ensureEvalScratch(n)

	minVal := math.Inf(1)
	maxVal := math.Inf(-1)
	scoredCount := 0

	for i := range n {
		ci := q.order[i]
		c := &q.candidates[ci]
		if !ctx.Budget.TryConsumePathQuery() {
			q.lastStats.BudgetExhausted = true
			if doFilter {
				for j := i; j < n; j++ {
					q.validMask[j] = false
					q.scoredMask[j] = false
				}
				break
			}
			for j := i; j < n; j++ {
				q.validMask[j] = true
				q.scoredMask[j] = false
			}
			break
		}
		q.lastStats.PathQueriesUsed++
		cost, ok := t.evalOne(q, from, c.Pos, filter)
		if !ok || math.IsNaN(cost) || math.IsInf(cost, 0) {
			q.validMask[i] = !doFilter
			q.scoredMask[i] = false
			continue
		}
		if doFilter && !t.Filter.Contains(cost) {
			q.validMask[i] = false
			q.scoredMask[i] = false
			continue
		}
		q.validMask[i] = true
		q.scoredMask[i] = doScore
		q.rawVals[i] = cost
		if doScore {
			if cost < minVal {
				minVal = cost
			}
			if cost > maxVal {
				maxVal = cost
			}
			scoredCount++
		}
	}

	q.commitEval(n, doScore && scoredCount > 0, minVal, maxVal, t.NormMin, t.NormMax, t.Weight, t.Invert)
}

func (t *PathDistanceTest) stepTest(q *Query, ctx Context, budget *ai.QueryBudget) bool {
	if t == nil {
		return true
	}
	from := resolveOrigin3D(t.From, ai.OriginQuerier, t.CustomFrom, ctx)
	filter := effectiveFilter(t.NavFilter)
	doFilter := t.Purpose != ai.TestScoreOnly
	doScore := t.Purpose != ai.TestFilterOnly && t.Weight != 0 && !math.IsNaN(t.Weight) && !math.IsInf(t.Weight, 0)

	n := len(q.order)
	if !q.stepActive {
		q.ensureEvalScratch(n)
		q.stepCursor = 0
		q.stepMinVal = math.Inf(1)
		q.stepMaxVal = math.Inf(-1)
		q.stepScored = 0
		q.stepActive = true
	}

	for q.stepCursor < n {
		if !budget.TryConsumePathQuery() {
			q.lastStats.BudgetExhausted = true
			return false
		}
		i := q.stepCursor
		ci := q.order[i]
		c := &q.candidates[ci]
		q.lastStats.PathQueriesUsed++
		cost, ok := t.evalOne(q, from, c.Pos, filter)
		if !ok || math.IsNaN(cost) || math.IsInf(cost, 0) {
			q.validMask[i] = !doFilter
			q.scoredMask[i] = false
		} else if doFilter && !t.Filter.Contains(cost) {
			q.validMask[i] = false
			q.scoredMask[i] = false
		} else {
			q.validMask[i] = true
			q.scoredMask[i] = doScore
			q.rawVals[i] = cost
			if doScore {
				if cost < q.stepMinVal {
					q.stepMinVal = cost
				}
				if cost > q.stepMaxVal {
					q.stepMaxVal = cost
				}
				q.stepScored++
			}
		}
		q.stepCursor++
	}

	q.commitEval(n, doScore && q.stepScored > 0, q.stepMinVal, q.stepMaxVal, t.NormMin, t.NormMax, t.Weight, t.Invert)
	q.stepActive = false
	q.stepCursor = 0
	return true
}

// InfluenceTest reads the 3D NavMesh-polygon influence value from a NavInfluenceMap at each candidate.
type InfluenceTest struct {
	// Map is the 3D NavInfluenceMap sampled at each candidate's polygon / 3D position.
	Map *NavInfluenceMap
	// NavFilter optionally restricts which polygons are sampled (zero defaults to pathfind3d.DefaultNavFilter()).
	NavFilter pathfind3d.NavFilter
	// SnapExtent optionally allows snapping off-mesh candidates (such as wall-adjacent cover points)
	// to the nearest polygon within half-extents.
	SnapExtent math3d.Vec3
	// OutOfBoundsValue is used when a candidate does not map to a polygon and RejectOutOfBounds is false.
	OutOfBoundsValue float64
	// RejectOutOfBounds filters out candidates not on a matching polygon when Purpose allows filtering.
	RejectOutOfBounds bool
	// Purpose selects filtering, scoring, or both (defaults to ai.TestFilterAndScore).
	Purpose ai.TestPurpose
	// Filter optionally restricts acceptable influence values.
	Filter ai.FloatRange
	// NormMin and NormMax optionally specify fixed normalization bounds.
	NormMin, NormMax float64
	// Weight scales the normalized [0, 1] score contribution.
	Weight float64
	// Invert flips the normalized score (1 - norm) so lower influence (e.g. lower threat) scores higher.
	Invert bool
}

func (t *InfluenceTest) isBudgeted() bool { return false }

func (t *InfluenceTest) runTest(q *Query, _ Context) {
	if t == nil {
		return
	}
	filter := effectiveFilter(t.NavFilter)
	q.evalContinuous(t.Purpose, t.Filter, t.NormMin, t.NormMax, t.Weight, t.Invert, func(c *Candidate) (float64, bool) {
		if t.Map == nil {
			if t.RejectOutOfBounds {
				return 0, false
			}
			return t.OutOfBoundsValue, true
		}
		v, ok := t.Map.sampleCandidate(c, t.SnapExtent, filter)
		if !ok {
			if t.RejectOutOfBounds {
				return 0, false
			}
			return t.OutOfBoundsValue, true
		}
		return float64(v), true
	})
}

func (t *InfluenceTest) stepTest(q *Query, ctx Context, _ *ai.QueryBudget) bool {
	t.runTest(q, ctx)
	return true
}

// CoverHeightTest filters and/or scores candidates based on their ai.CoverHeight.
type CoverHeightTest struct {
	// MinHeight filters out candidates with Height < MinHeight when Purpose allows filtering (0 disables).
	MinHeight ai.CoverHeight
	// Prefer selects which ai.CoverHeight earns Weight (defaults to ai.CoverFull when 0).
	Prefer ai.CoverHeight
	// Purpose selects filtering, scoring, or both (defaults to ai.TestFilterAndScore).
	Purpose ai.TestPurpose
	// Weight scales the score contribution (1 when candidate.Height == Prefer, 0 otherwise).
	Weight float64
}

func (t *CoverHeightTest) isBudgeted() bool { return false }

func (t *CoverHeightTest) runTest(q *Query, _ Context) {
	if t == nil {
		return
	}
	prefer := t.Prefer
	if prefer != ai.CoverHalf && prefer != ai.CoverFull {
		prefer = ai.CoverFull
	}
	doFilter := t.Purpose != ai.TestScoreOnly
	doScore := t.Purpose != ai.TestFilterOnly && t.Weight != 0 && !math.IsNaN(t.Weight) && !math.IsInf(t.Weight, 0)

	writeIdx := 0
	for i := range q.order {
		ci := q.order[i]
		c := &q.candidates[ci]
		if doFilter && t.MinHeight != 0 && c.Height < t.MinHeight {
			continue
		}
		if doScore && c.Height == prefer {
			c.Score += t.Weight
		}
		q.order[writeIdx] = ci
		writeIdx++
	}
	q.order = q.order[:writeIdx]
}

func (t *CoverHeightTest) stepTest(q *Query, ctx Context, _ *ai.QueryBudget) bool {
	t.runTest(q, ctx)
	return true
}

// CustomTest runs a user-supplied 3D scoring/filtering callback on each surviving candidate.
type CustomTest struct {
	// Eval returns a raw numeric value and whether the candidate is valid.
	Eval func(ctx Context, c Candidate) (value float64, ok bool)
	// Purpose selects filtering, scoring, or both (defaults to ai.TestFilterAndScore).
	Purpose ai.TestPurpose
	// Filter optionally restricts acceptable raw values.
	Filter ai.FloatRange
	// NormMin and NormMax optionally specify fixed normalization bounds.
	NormMin, NormMax float64
	// Weight scales the normalized [0, 1] score contribution.
	Weight float64
	// Invert flips the normalized score (1 - norm).
	Invert bool
}

func (t *CustomTest) isBudgeted() bool { return false }

func (t *CustomTest) runTest(q *Query, ctx Context) {
	if t == nil || t.Eval == nil {
		return
	}
	q.evalContinuous(t.Purpose, t.Filter, t.NormMin, t.NormMax, t.Weight, t.Invert, func(c *Candidate) (float64, bool) {
		return t.Eval(ctx, *c)
	})
}

func (t *CustomTest) stepTest(q *Query, ctx Context, _ *ai.QueryBudget) bool {
	t.runTest(q, ctx)
	return true
}

// Query executes a 3D EQS pipeline: generate 3D candidate positions, exclude points reserved by
// other agents, evaluate ordered filter/score tests within any configured ai.QueryBudget, and
// sort surviving candidates deterministically by descending score.
//
// Query supports both synchronous single-step evaluation (Run, RunInto, Best, RunAndReserve)
// and multi-step time-sliced evaluation across frames (Start, Step, Done, BestResult,
// ResultsInto, ReserveBest). All internal scratch buffers are reused so hot paths perform zero
// heap allocations after warm-up. Query is not safe for concurrent use.
type Query struct {
	// Generators produce 3D candidate positions in declaration order.
	Generators []Generator
	// Tests evaluate surviving candidates in declaration order.
	// Place cheap filters/scorers (Distance, Elevation, Dot, CoverHeight, Influence) before
	// expensive budgeted tests (LOS, PathDistance) so step budgets evaluate the best candidates first.
	Tests []Test

	candidates []Candidate
	order      []int
	rawVals    []float64
	validMask  []bool
	scoredMask []bool
	navQuery   *pathfind3d.NavMeshQuery
	tiledQuery *pathfind3d.TiledNavMeshQuery
	pathBuf    []math3d.Vec3
	lastStats  ai.QueryStats

	// Time-sliced execution state for Start / Step.
	slicedCtx  Context
	testIdx    int
	stepActive bool
	stepCursor int
	stepMinVal float64
	stepMaxVal float64
	stepScored int
	done       bool
}

// NewQuery returns a 3D Query configured with the given generators and tests.
func NewQuery(generators []Generator, tests ...Test) *Query {
	return &Query{
		Generators: generators,
		Tests:      tests,
	}
}

// LastStats returns diagnostic counts from the most recent Run, RunInto, Best, RunAndReserve,
// or Start/Step execution.
func (q *Query) LastStats() ai.QueryStats {
	if q == nil {
		return ai.QueryStats{}
	}
	return q.lastStats
}

// Run executes the query synchronously and returns a newly allocated slice of surviving 3D
// candidates sorted deterministically from highest to lowest Score.
func (q *Query) Run(ctx Context) []Candidate {
	return q.RunInto(nil, ctx)
}

// RunInto executes the query synchronously and appends surviving candidates in deterministic
// descending Score order into dst[:0], performing zero heap allocations after warm-up.
func (q *Query) RunInto(dst []Candidate, ctx Context) []Candidate {
	if q == nil {
		return dst[:0]
	}
	q.execute(ctx)
	return q.ResultsInto(dst)
}

// Best executes the query synchronously and returns the highest-scoring surviving candidate without allocating.
func (q *Query) Best(ctx Context) (Candidate, bool) {
	if q == nil {
		return Candidate{}, false
	}
	q.execute(ctx)
	return q.BestResult()
}

// RunAndReserve executes the query synchronously, picks the highest-scoring surviving candidate,
// and reserves it for ctx.QuerierID on ctx.Reservations (when non-nil) for timeout (or
// DefaultTimeout when <= 0).
func (q *Query) RunAndReserve(ctx Context, timeout time.Duration) (Candidate, bool) {
	best, ok := q.Best(ctx)
	if !ok {
		return Candidate{}, false
	}
	if ctx.Reservations != nil && ctx.QuerierID != 0 {
		if !ctx.Reservations.Reserve(ctx.QuerierID, best, timeout) {
			return Candidate{}, false
		}
	}
	return best, true
}

// Start begins a time-sliced query using ctx: it generates candidates, excludes points reserved
// by other agents, and prepares ordered test execution so subsequent Step calls can advance
// expensive raycast and path tests across multiple simulation steps without exceeding budget.
func (q *Query) Start(ctx Context) {
	if q == nil {
		return
	}
	q.slicedCtx = ctx
	q.testIdx = 0
	q.stepActive = false
	q.stepCursor = 0
	q.done = false

	q.prepareCandidates(ctx)
	if len(q.order) == 0 {
		q.finishSliced()
		return
	}
	// Run leading non-budgeted tests immediately so preliminary scores are ready before Step.
	q.advanceNonBudgeted()
}

// Step advances a time-sliced query started with Start, consuming at most the remaining raycasts
// and path queries available in budget (or ctx.Budget if budget is nil). It returns true once
// all tests have completed and final results are ready via BestResult, ResultsInto, or ReserveBest.
func (q *Query) Step(budget *ai.QueryBudget) bool {
	if q == nil {
		return true
	}
	if q.done {
		return true
	}
	if budget == nil {
		budget = q.slicedCtx.Budget
	}
	for q.testIdx < len(q.Tests) && len(q.order) > 0 {
		test := q.Tests[q.testIdx]
		if test == nil {
			q.testIdx++
			continue
		}
		if test.isBudgeted() {
			if !q.stepActive && budget != nil {
				sortOrderByPreliminaryScore(q.order, q.candidates)
			}
			if !test.stepTest(q, q.slicedCtx, budget) {
				return false
			}
		} else {
			test.runTest(q, q.slicedCtx)
		}
		q.testIdx++
	}
	q.finishSliced()
	return true
}

// Done reports whether the current or most recent query has completed.
func (q *Query) Done() bool {
	if q == nil {
		return true
	}
	return q.done
}

// BestResult returns the highest-scoring surviving candidate from the completed query without allocating.
func (q *Query) BestResult() (Candidate, bool) {
	if q == nil || !q.done || len(q.order) == 0 {
		return Candidate{}, false
	}
	return q.candidates[q.order[0]], true
}

// ResultsInto appends all surviving candidates of the completed query into dst[:0] in deterministic
// descending Score order without allocating when dst has sufficient capacity.
func (q *Query) ResultsInto(dst []Candidate) []Candidate {
	if q == nil || !q.done {
		return dst[:0]
	}
	dst = dst[:0]
	for _, ci := range q.order {
		dst = append(dst, q.candidates[ci])
	}
	return dst
}

// ReserveBest reserves the highest-scoring surviving candidate of a completed time-sliced query
// that is not currently claimed by another agent on ctx.Reservations, falling through to the
// next surviving candidate if an earlier spot was reserved while the query was time-slicing.
func (q *Query) ReserveBest(ctx Context, timeout time.Duration) (Candidate, bool) {
	if q == nil || !q.done || len(q.order) == 0 {
		return Candidate{}, false
	}
	for _, ci := range q.order {
		c := q.candidates[ci]
		if ctx.Reservations != nil && ctx.QuerierID != 0 {
			if !ctx.Reservations.Reserve(ctx.QuerierID, c, timeout) {
				continue
			}
		}
		return c, true
	}
	return Candidate{}, false
}

func (q *Query) advanceNonBudgeted() {
	for q.testIdx < len(q.Tests) && len(q.order) > 0 {
		test := q.Tests[q.testIdx]
		if test == nil {
			q.testIdx++
			continue
		}
		if test.isBudgeted() {
			return
		}
		test.runTest(q, q.slicedCtx)
		q.testIdx++
	}
	q.finishSliced()
}

func (q *Query) finishSliced() {
	if len(q.order) > 1 {
		sortOrderFinal(q.order, q.candidates)
	}
	q.lastStats.CandidatesSurviving = len(q.order)
	q.done = true
}

func (q *Query) prepareCandidates(ctx Context) {
	q.lastStats = ai.QueryStats{}
	q.candidates = q.candidates[:0]
	for _, gen := range q.Generators {
		if gen != nil {
			q.candidates = gen.Generate(ctx, q.candidates)
		}
	}
	q.lastStats.CandidatesGenerated = len(q.candidates)
	q.order = q.order[:0]
	if len(q.candidates) == 0 {
		return
	}
	for i := range q.candidates {
		q.candidates[i].Score = 0
		if ctx.Reservations != nil {
			c := &q.candidates[i]
			if ctx.Reservations.IsReservedByOther(ctx.QuerierID, c.CoverID, c.Pos) {
				continue
			}
		}
		q.order = append(q.order, i)
	}
}

func (q *Query) execute(ctx Context) {
	q.stepActive = false
	q.stepCursor = 0
	q.testIdx = 0
	q.done = false

	q.prepareCandidates(ctx)
	for _, test := range q.Tests {
		if len(q.order) == 0 {
			break
		}
		if test == nil {
			continue
		}
		if test.isBudgeted() && ctx.Budget != nil {
			sortOrderByPreliminaryScore(q.order, q.candidates)
		}
		test.runTest(q, ctx)
	}

	if len(q.order) > 1 {
		sortOrderFinal(q.order, q.candidates)
	}
	q.lastStats.CandidatesSurviving = len(q.order)
	q.done = true
}

func (q *Query) ensureEvalScratch(n int) {
	if cap(q.rawVals) < n {
		q.rawVals = make([]float64, n)
	} else {
		q.rawVals = q.rawVals[:n]
	}
	if cap(q.validMask) < n {
		q.validMask = make([]bool, n)
	} else {
		q.validMask = q.validMask[:n]
	}
	if cap(q.scoredMask) < n {
		q.scoredMask = make([]bool, n)
	} else {
		q.scoredMask = q.scoredMask[:n]
	}
}

func (q *Query) evalContinuous(
	purpose ai.TestPurpose,
	filter ai.FloatRange,
	normMin, normMax float64,
	weight float64,
	invert bool,
	fn func(c *Candidate) (float64, bool),
) {
	n := len(q.order)
	q.ensureEvalScratch(n)

	doFilter := purpose != ai.TestScoreOnly
	doScore := purpose != ai.TestFilterOnly && weight != 0 && !math.IsNaN(weight) && !math.IsInf(weight, 0)

	minVal := math.Inf(1)
	maxVal := math.Inf(-1)
	scoredCount := 0

	for i := range n {
		ci := q.order[i]
		val, ok := fn(&q.candidates[ci])
		if !ok || math.IsNaN(val) || math.IsInf(val, 0) {
			q.validMask[i] = !doFilter
			q.scoredMask[i] = false
			continue
		}
		if doFilter && !filter.Contains(val) {
			q.validMask[i] = false
			q.scoredMask[i] = false
			continue
		}
		q.validMask[i] = true
		q.scoredMask[i] = doScore
		q.rawVals[i] = val
		if doScore {
			if val < minVal {
				minVal = val
			}
			if val > maxVal {
				maxVal = val
			}
			scoredCount++
		}
	}

	q.commitEval(n, doScore && scoredCount > 0, minVal, maxVal, normMin, normMax, weight, invert)
}

func (q *Query) commitEval(n int, doScore bool, dynMin, dynMax, normMin, normMax, weight float64, invert bool) {
	useFixed := normMax > normMin && !math.IsNaN(normMin) && !math.IsNaN(normMax) && !math.IsInf(normMin, 0) && !math.IsInf(normMax, 0)
	lo, hi := dynMin, dynMax
	if useFixed {
		lo, hi = normMin, normMax
	}
	span := hi - lo

	writeIdx := 0
	for i := range n {
		if !q.validMask[i] {
			continue
		}
		ci := q.order[i]
		if doScore && q.scoredMask[i] {
			var norm float64
			if span <= 0 {
				norm = 1
			} else {
				v := q.rawVals[i]
				if useFixed {
					if v < lo {
						v = lo
					} else if v > hi {
						v = hi
					}
				}
				norm = (v - lo) / span
			}
			if invert {
				norm = 1 - norm
			}
			q.candidates[ci].Score += norm * weight
		}
		q.order[writeIdx] = ci
		writeIdx++
	}
	q.order = q.order[:writeIdx]
}

// --- Shared math & deterministic zero-alloc sorting helpers ---

func effectiveFilter(f pathfind3d.NavFilter) pathfind3d.NavFilter {
	if f.IncludeFlags == 0 && f.ExcludeFlags == 0 && len(f.AreaCosts) == 0 && len(f.ExcludedAreas) == 0 {
		return pathfind3d.DefaultNavFilter()
	}
	return f
}

func defaultProjectionExtent(ext math3d.Vec3, defXZ float32) math3d.Vec3 {
	if ext.X <= 0 || math.IsNaN(float64(ext.X)) || math.IsInf(float64(ext.X), 0) {
		ext.X = defXZ
	}
	if ext.Y <= 0 || math.IsNaN(float64(ext.Y)) || math.IsInf(float64(ext.Y), 0) {
		ext.Y = 2.0
	}
	if ext.Z <= 0 || math.IsNaN(float64(ext.Z)) || math.IsInf(float64(ext.Z), 0) {
		ext.Z = defXZ
	}
	return ext
}

func isFiniteVec3(v math3d.Vec3) bool {
	return !math.IsNaN(float64(v.X)) && !math.IsInf(float64(v.X), 0) &&
		!math.IsNaN(float64(v.Y)) && !math.IsInf(float64(v.Y), 0) &&
		!math.IsNaN(float64(v.Z)) && !math.IsInf(float64(v.Z), 0)
}

func dist3DSq64(a, b math3d.Vec3) float64 {
	dx := float64(a.X) - float64(b.X)
	dy := float64(a.Y) - float64(b.Y)
	dz := float64(a.Z) - float64(b.Z)
	return dx*dx + dy*dy + dz*dz
}

func dist3D64(a, b math3d.Vec3) float64 {
	dx := float64(a.X) - float64(b.X)
	dy := float64(a.Y) - float64(b.Y)
	dz := float64(a.Z) - float64(b.Z)
	return math.Sqrt(dx*dx + dy*dy + dz*dz)
}

func normalizeVec3(v math3d.Vec3, horizontalOnly bool) (math3d.Vec3, bool) {
	x := float64(v.X)
	y := float64(v.Y)
	z := float64(v.Z)
	if horizontalOnly {
		y = 0
	}
	if math.IsNaN(x) || math.IsNaN(y) || math.IsNaN(z) || math.IsInf(x, 0) || math.IsInf(y, 0) || math.IsInf(z, 0) {
		return math3d.Vec3{}, false
	}
	l := math.Sqrt(x*x + y*y + z*z)
	if !(l > 1e-9) {
		return math3d.Vec3{}, false
	}
	inv := 1 / l
	return math3d.Vec3{X: float32(x * inv), Y: float32(y * inv), Z: float32(z * inv)}, true
}

func polylineLength3D(pts []math3d.Vec3) float64 {
	var total float64
	for i := 1; i < len(pts); i++ {
		total += dist3D64(pts[i-1], pts[i])
	}
	return total
}

func aabbIntersectsSphere(b math3d.AABB, c math3d.Vec3, r float64) bool {
	var d2 float64
	if c.X < b.Min.X {
		dx := float64(b.Min.X - c.X)
		d2 += dx * dx
	} else if c.X > b.Max.X {
		dx := float64(c.X - b.Max.X)
		d2 += dx * dx
	}
	if c.Y < b.Min.Y {
		dy := float64(b.Min.Y - c.Y)
		d2 += dy * dy
	} else if c.Y > b.Max.Y {
		dy := float64(c.Y - b.Max.Y)
		d2 += dy * dy
	}
	if c.Z < b.Min.Z {
		dz := float64(b.Min.Z - c.Z)
		d2 += dz * dz
	} else if c.Z > b.Max.Z {
		dz := float64(c.Z - b.Max.Z)
		d2 += dz * dz
	}
	return d2 <= r*r+1e-6
}

func prelimBetter(a, b int, cands []Candidate) bool {
	sa, sb := cands[a].Score, cands[b].Score
	if sa != sb {
		return sa > sb
	}
	return a < b
}

func sortOrderByPreliminaryScore(order []int, cands []Candidate) {
	n := len(order)
	if n <= 1 {
		return
	}
	for i := n/2 - 1; i >= 0; i-- {
		siftDownPrelim(order, cands, i, n)
	}
	for end := n - 1; end > 0; end-- {
		order[0], order[end] = order[end], order[0]
		siftDownPrelim(order, cands, 0, end)
	}
}

func siftDownPrelim(order []int, cands []Candidate, root, end int) {
	for {
		child := 2*root + 1
		if child >= end {
			return
		}
		if child+1 < end && prelimBetter(order[child], order[child+1], cands) {
			child++
		}
		if !prelimBetter(order[root], order[child], cands) {
			return
		}
		order[root], order[child] = order[child], order[root]
		root = child
	}
}

func finalBetter(a, b int, cands []Candidate) bool {
	ca, cb := &cands[a], &cands[b]
	if ca.Score != cb.Score {
		return ca.Score > cb.Score
	}
	if ca.CoverID != cb.CoverID {
		return ca.CoverID < cb.CoverID
	}
	if ca.Pos.Y != cb.Pos.Y {
		return ca.Pos.Y < cb.Pos.Y
	}
	if ca.Pos.Z != cb.Pos.Z {
		return ca.Pos.Z < cb.Pos.Z
	}
	if ca.Pos.X != cb.Pos.X {
		return ca.Pos.X < cb.Pos.X
	}
	if ca.Facing.Y != cb.Facing.Y {
		return ca.Facing.Y < cb.Facing.Y
	}
	if ca.Facing.Z != cb.Facing.Z {
		return ca.Facing.Z < cb.Facing.Z
	}
	if ca.Facing.X != cb.Facing.X {
		return ca.Facing.X < cb.Facing.X
	}
	return a < b
}

func sortOrderFinal(order []int, cands []Candidate) {
	n := len(order)
	if n <= 1 {
		return
	}
	for i := n/2 - 1; i >= 0; i-- {
		siftDownFinal(order, cands, i, n)
	}
	for end := n - 1; end > 0; end-- {
		order[0], order[end] = order[end], order[0]
		siftDownFinal(order, cands, 0, end)
	}
}

func siftDownFinal(order []int, cands []Candidate, root, end int) {
	for {
		child := 2*root + 1
		if child >= end {
			return
		}
		if child+1 < end && finalBetter(order[child], order[child+1], cands) {
			child++
		}
		if !finalBetter(order[root], order[child], cands) {
			return
		}
		order[root], order[child] = order[child], order[root]
		root = child
	}
}

func navGridHitLess(a, b navGridHit) bool {
	if a.iz != b.iz {
		return a.iz < b.iz
	}
	if a.ix != b.ix {
		return a.ix < b.ix
	}
	if a.y != b.y {
		return a.y < b.y
	}
	if a.polyIdx != b.polyIdx {
		return a.polyIdx < b.polyIdx
	}
	if a.polyRef.Tile.X != b.polyRef.Tile.X {
		return a.polyRef.Tile.X < b.polyRef.Tile.X
	}
	if a.polyRef.Tile.Z != b.polyRef.Tile.Z {
		return a.polyRef.Tile.Z < b.polyRef.Tile.Z
	}
	return a.polyRef.Poly < b.polyRef.Poly
}

func sortNavGridHits(hits []navGridHit) {
	n := len(hits)
	if n <= 1 {
		return
	}
	for i := n/2 - 1; i >= 0; i-- {
		siftDownNavHit(hits, i, n)
	}
	for end := n - 1; end > 0; end-- {
		hits[0], hits[end] = hits[end], hits[0]
		siftDownNavHit(hits, 0, end)
	}
}

func siftDownNavHit(hits []navGridHit, root, end int) {
	for {
		child := 2*root + 1
		if child >= end {
			return
		}
		if child+1 < end && navGridHitLess(hits[child], hits[child+1]) {
			child++
		}
		if !navGridHitLess(hits[root], hits[child]) {
			return
		}
		hits[root], hits[child] = hits[child], hits[root]
		root = child
	}
}
