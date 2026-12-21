package physics

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
	"github.com/nsgo-dev/nsgo/core"
)

// TestMotionResult describes the outcome of World.TestMotion or World.MoveAndCollide.
type TestMotionResult struct {
	// Hit reports whether the motion encountered a blocking collider (or an initial overlap
	// when RecoveryAsCollision is set or overlap could not be resolved).
	Hit bool
	// SafeFraction is the largest fraction in [0, 1] along (dx, dy) clear of blocking colliders
	// by SafeMargin. Equals 1 when Hit is false (0 for invalid inputs).
	SafeFraction float32
	// UnsafeFraction is the earliest fraction in [0, 1] along (dx, dy) at which the body
	// contacts the blocking collider. Equals 1 when Hit is false (0 for invalid inputs).
	UnsafeFraction float32
	// Travel is the safe displacement along (dx, dy) before stopping at the first contact.
	Travel core.Point
	// Remainder is the blocked portion of (dx, dy) remaining after Travel.
	Remainder core.Point
	// Recovery is the depenetration offset applied at the starting pose before sweeping.
	Recovery core.Point
	// Recovered reports whether depenetration recovery moved the body out of an initial overlap.
	Recovered bool
	// Body is non-nil when the blocking collider is a Body in World.Bodies.
	Body *Body
	// RigidBody is non-nil when the blocking collider is a RigidBody collider.
	RigidBody *RigidBody
	// Tile is true when the blocking collider is a tile in World.Tiles or World.TileLayers at (Col, Row).
	Tile      bool
	Col, Row  int
	TileFlags TileFlags
	// TileSurface holds the contacted tile's surface material and constant surface velocity when available.
	TileSurface TileSurface
	// SurfaceVelocity is the world-space velocity of the contacted surface at Point.
	SurfaceVelocity core.Point
	// Point is the world-space contact point on the blocking collider.
	Point core.Point
	// NormalX and NormalY form the unit surface normal pointing from the blocking collider toward the body.
	NormalX float32
	NormalY float32
	// Depth is the penetration depth when reporting an overlap or recovery contact (0 for separated sweep hits).
	Depth float32
}

// TestMotion performs a non-mutating motion test of body along displacement (dx, dy) against
// bodies in w.Bodies, matching rigid bodies in w.RigidWorld (and opts.RigidBodies — static by default,
// plus kinematic and dynamic rigid bodies when MoveOptions.CollideKinematicRigid or PushDynamicRigid is set),
// and tiles in w.Tiles and w.TileLayers, honoring Layer/Mask, IgnoreCollision, OneWay, ExcludeRigidBodies,
// compound child layers and sensors, depenetration recovery, and optional MoveOptions.SafeMargin.
// It never mutates body or w.
func (w *World) TestMotion(body *Body, dx, dy float32, opts ...MoveOptions) (TestMotionResult, bool) {
	var opt MoveOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	res, _, _, hit := w.testMotionCore(body, dx, dy, opt)
	return res, hit
}

// MoveAndCollide moves body along displacement (dx, dy) up to the first blocking contact and
// stops without sliding, returning the exact same TestMotionResult and hit flag as World.TestMotion.
// It translates body by Recovery + Travel and leaves body's velocity and floor/wall flags unchanged.
func (w *World) MoveAndCollide(body *Body, dx, dy float32, opts ...MoveOptions) (TestMotionResult, bool) {
	var opt MoveOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	res, netDX, netDY, hit := w.testMotionCore(body, dx, dy, opt)
	if body != nil && (netDX != 0 || netDY != 0) {
		translateBodyExact(body, netDX, netDY)
	}
	return res, hit
}

func (w *World) testMotionCore(body *Body, dx, dy float32, opt MoveOptions) (res TestMotionResult, netDX, netDY float64, hit bool) {
	if body == nil || !shapeValid2D(body.Shape) || !isFinite32(dx) || !isFinite32(dy) || !isFinite32(opt.SafeMargin) || opt.SafeMargin < 0 {
		return TestMotionResult{}, 0, 0, false
	}
	fx, fy := float64(dx), float64(dy)
	safeMargin := float64(opt.SafeMargin)

	var grid TileGrid
	if w != nil {
		grid = w.Tiles
	}
	if w == nil && len(opt.RigidBodies) == 0 && grid == nil {
		return TestMotionResult{
			Hit:            false,
			SafeFraction:   1,
			UnsafeFraction: 1,
			Travel:         core.Point{X: core.Points(fx), Y: core.Points(fy)},
		}, fx, fy, false
	}

	var singleBuf [1]compoundSlideChild
	var movers []compoundSlideChild
	if body.Shape.Kind == ShapeCompound {
		if body.Shape.Compound == nil || len(body.Shape.Compound.Children) == 0 {
			return TestMotionResult{
				Hit:            false,
				SafeFraction:   1,
				UnsafeFraction: 1,
				Travel:         core.Point{X: core.Points(fx), Y: core.Points(fy)},
			}, fx, fy, false
		}
		movers = make([]compoundSlideChild, 0, len(body.Shape.Compound.Children))
		for i := range body.Shape.Compound.Children {
			ch := body.Shape.Compound.Children[i]
			if ch.Sensor || ch.Shape.Empty() || ch.Shape.Kind == ShapeChain {
				continue
			}
			if h, ok := childHullAt(ch, 0, 0, 0); ok && h.hasArea() {
				movers = append(movers, compoundSlideChild{
					h:     h,
					layer: childEffectiveLayer(ch.Layer, body.Layer),
					mask:  childEffectiveMask(ch.Mask, body.Mask),
				})
			}
		}
		if len(movers) == 0 {
			return TestMotionResult{
				Hit:            false,
				SafeFraction:   1,
				UnsafeFraction: 1,
				Travel:         core.Point{X: core.Points(fx), Y: core.Points(fy)},
			}, fx, fy, false
		}
	} else {
		baseHull, ok := shapeHull(body.Shape)
		if !ok || !baseHull.hasArea() {
			return TestMotionResult{
				Hit:            false,
				SafeFraction:   1,
				UnsafeFraction: 1,
				Travel:         core.Point{X: core.Points(fx), Y: core.Points(fy)},
			}, fx, fy, false
		}
		singleBuf[0] = compoundSlideChild{h: baseHull, layer: body.Layer, mask: body.Mask}
		movers = singleBuf[:]
	}

	cfg := resolveSlideConfig(opt)
	exactCfg := cfg
	exactCfg.safeMargin = 0
	exactCfg.oneWayPad = 0

	// 1. Pre-sweep depenetration recovery against solid colliders.
	var recX, recY float64
	recovered := false
	var firstRecHit sweepHit
	for range slideDepenIters {
		ov, found := w.deepestSolidOverlapMulti(body, movers, recX, recY, exactCfg, grid, opt.RigidBodies, opt.Exclude)
		if !found || ov.pushDepth <= 0 {
			break
		}
		if !recovered {
			firstRecHit = ov
			recovered = true
		}
		push := ov.pushDepth
		if ov.nx != 0 && ov.ny != 0 {
			push += slideDepenNudge
		}
		recX += float64(ov.nx * push)
		recY += float64(ov.ny * push)
	}

	// 2. If still overlapping after recovery (e.g. wedged between opposing colliders), stop immediately.
	if ov, found := w.deepestSolidOverlapMulti(body, movers, recX, recY, exactCfg, grid, opt.RigidBodies, opt.Exclude); found && ov.pushDepth > 0 {
		out := testMotionResultFromHit(ov, 0, 0, 0, 0, fx, fy, recX, recY, recovered, ov.pushDepth)
		return out, recX, recY, true
	}

	// 3. Zero-displacement test.
	dLen := detmath.Hypot(fx, fy)
	if dLen == 0 {
		if recovered && opt.RecoveryAsCollision {
			out := testMotionResultFromHit(firstRecHit, 1, 1, 0, 0, 0, 0, recX, recY, true, firstRecHit.pushDepth)
			return out, recX, recY, true
		}
		return TestMotionResult{
			Hit:            false,
			SafeFraction:   1,
			UnsafeFraction: 1,
			Recovery:       core.Point{X: core.Points(recX), Y: core.Points(recY)},
			Recovered:      recovered,
		}, recX, recY, false
	}

	// 4. Single-hit sweep from recovered pose along (dx, dy).
	var exactHit sweepHit
	for i := range movers {
		cur := translateHull(&movers[i].h, recX, recY)
		cand := w.sweepAll(body, movers[i].layer, movers[i].mask, &cur, fx, fy, exactCfg, grid, opt.RigidBodies, opt.Exclude)
		if cand.hit && (!exactHit.hit || cand.t < exactHit.t) {
			exactHit = cand
		}
	}

	var hitInfo sweepHit
	var safeFrac, unsafeFrac, hitDepth float64
	if safeMargin == 0 {
		if !exactHit.hit {
			if recovered && opt.RecoveryAsCollision {
				out := testMotionResultFromHit(firstRecHit, 1, 1, fx, fy, 0, 0, recX, recY, true, firstRecHit.pushDepth)
				return out, recX + fx, recY + fy, true
			}
			return TestMotionResult{
				Hit:            false,
				SafeFraction:   1,
				UnsafeFraction: 1,
				Travel:         core.Point{X: core.Points(fx), Y: core.Points(fy)},
				Recovery:       core.Point{X: core.Points(recX), Y: core.Points(recY)},
				Recovered:      recovered,
			}, recX + fx, recY + fy, false
		}
		hitInfo = exactHit
		if exactHit.pushDepth > 0 {
			recX += float64(exactHit.nx * exactHit.pushDepth)
			recY += float64(exactHit.ny * exactHit.pushDepth)
			recovered = true
			hitDepth = exactHit.pushDepth
		}
		unsafeFrac = min(max(exactHit.t, 0.0), 1.0)
		safeFrac = unsafeFrac
	} else {
		safeCfg := cfg
		safeCfg.oneWayPad = safeMargin
		var safeHit sweepHit
		for i := range movers {
			inflated := translateHull(&movers[i].h, recX, recY)
			inflated.r += safeMargin
			cand := w.sweepAll(body, movers[i].layer, movers[i].mask, &inflated, fx, fy, safeCfg, grid, opt.RigidBodies, opt.Exclude)
			if cand.hit && (!safeHit.hit || cand.t < safeHit.t) {
				safeHit = cand
			}
		}
		if !safeHit.hit && !exactHit.hit {
			if recovered && opt.RecoveryAsCollision {
				out := testMotionResultFromHit(firstRecHit, 1, 1, fx, fy, 0, 0, recX, recY, true, firstRecHit.pushDepth)
				return out, recX + fx, recY + fy, true
			}
			return TestMotionResult{
				Hit:            false,
				SafeFraction:   1,
				UnsafeFraction: 1,
				Travel:         core.Point{X: core.Points(fx), Y: core.Points(fy)},
				Recovery:       core.Point{X: core.Points(recX), Y: core.Points(recY)},
				Recovered:      recovered,
			}, recX + fx, recY + fy, false
		}
		switch {
		case safeHit.hit && exactHit.hit:
			safeFrac = min(max(safeHit.t, 0.0), 1.0)
			unsafeFrac = min(max(exactHit.t, 0.0), 1.0)
			if safeFrac > unsafeFrac {
				safeFrac = unsafeFrac
			}
			if sameSweepCollider(safeHit, exactHit) {
				hitInfo = exactHit
				if exactHit.pushDepth > 0 {
					recX += float64(exactHit.nx * exactHit.pushDepth)
					recY += float64(exactHit.ny * exactHit.pushDepth)
					recovered = true
					hitDepth = exactHit.pushDepth
				}
			} else {
				hitInfo = safeHit
			}
		case safeHit.hit:
			safeFrac = min(max(safeHit.t, 0.0), 1.0)
			unsafeFrac = 1.0
			hitInfo = safeHit
		default:
			unsafeFrac = min(max(exactHit.t, 0.0), 1.0)
			safeFrac = unsafeFrac
			hitInfo = exactHit
			if exactHit.pushDepth > 0 {
				recX += float64(exactHit.nx * exactHit.pushDepth)
				recY += float64(exactHit.ny * exactHit.pushDepth)
				recovered = true
				hitDepth = exactHit.pushDepth
			}
		}
	}

	travelX := float64(fx * safeFrac)
	travelY := float64(fy * safeFrac)
	remX := fx - travelX
	remY := fy - travelY
	out := testMotionResultFromHit(hitInfo, safeFrac, unsafeFrac, travelX, travelY, remX, remY, recX, recY, recovered, hitDepth)
	return out, recX + travelX, recY + travelY, true
}

func sameSweepCollider(a, b sweepHit) bool {
	if a.body != nil || b.body != nil {
		return a.body == b.body
	}
	if a.rigid != nil || b.rigid != nil {
		return a.rigid == b.rigid
	}
	return a.tile && b.tile && a.col == b.col && a.row == b.row && a.tileFlags == b.tileFlags
}

func testMotionResultFromHit(
	h sweepHit,
	safeFrac, unsafeFrac float64,
	travelX, travelY float64,
	remX, remY float64,
	recX, recY float64,
	recovered bool,
	depth float64,
) TestMotionResult {
	nx, ny := float32(h.nx), float32(h.ny)
	if nx == 0 {
		nx = 0
	}
	if ny == 0 {
		ny = 0
	}
	return TestMotionResult{
		Hit:             true,
		SafeFraction:    float32(safeFrac),
		UnsafeFraction:  float32(unsafeFrac),
		Travel:          core.Point{X: core.Points(travelX), Y: core.Points(travelY)},
		Remainder:       core.Point{X: core.Points(remX), Y: core.Points(remY)},
		Recovery:        core.Point{X: core.Points(recX), Y: core.Points(recY)},
		Recovered:       recovered,
		Body:            h.body,
		RigidBody:       h.rigid,
		Tile:            h.tile,
		Col:             h.col,
		Row:             h.row,
		TileFlags:       h.tileFlags,
		TileSurface:     h.tileSurface,
		SurfaceVelocity: core.Point{X: core.Points(h.surfVX), Y: core.Points(h.surfVY)},
		Point:           core.Point{X: core.Points(h.posX), Y: core.Points(h.posY)},
		NormalX:         nx,
		NormalY:         ny,
		Depth:           float32(depth),
	}
}

func (w *World) deepestSolidOverlapMulti(
	body *Body,
	movers []compoundSlideChild,
	offX, offY float64,
	cfg slideConfig,
	grid TileGrid,
	extraRigid []*RigidBody,
	exclude []*Body,
) (sweepHit, bool) {
	var best sweepHit
	found := false
	for i := range movers {
		cur := translateHull(&movers[i].h, offX, offY)
		if cand, ok := w.deepestSolidOverlapHit(body, movers[i].layer, movers[i].mask, &cur, cfg, grid, extraRigid, exclude); ok && (!found || cand.pushDepth > best.pushDepth) {
			best, found = cand, true
		}
	}
	return best, found
}

func hullManifoldDeepestPoint(m *hullManifold) (px, py, depth float64) {
	if m.count == 0 {
		return 0, 0, 0
	}
	best := 0
	for i := 1; i < m.count; i++ {
		if m.points[i].depth > m.points[best].depth {
			best = i
		}
	}
	return m.points[best].x, m.points[best].y, m.points[best].depth
}

func overlapHullShapeDetailed(cur *hull, s Shape) (nx, ny, px, py, depth float64, ok bool) {
	if s.Kind == ShapeCompound {
		if s.Compound == nil {
			return 0, 0, 0, 0, 0, false
		}
		for i := range s.Compound.Children {
			ch := s.Compound.Children[i]
			if ch.Sensor || ch.Shape.Empty() {
				continue
			}
			if cnx, cny, cpx, cpy, cd, hit := overlapHullShapeDetailed(cur, ch.LocalShape()); hit && cd > depth {
				nx, ny, px, py, depth, ok = cnx, cny, cpx, cpy, cd, true
			}
		}
		return nx, ny, px, py, depth, ok
	}
	if s.Kind == ShapeChain {
		return overlapHullChainDetailed(cur, s.Chain)
	}
	hb, valid := shapeHull(s)
	if !valid {
		return 0, 0, 0, 0, 0, false
	}
	m := collideHulls(cur, &hb)
	if m.count == 0 {
		return 0, 0, 0, 0, 0, false
	}
	cpx, cpy, d := hullManifoldDeepestPoint(&m)
	if d <= 0 {
		return 0, 0, 0, 0, 0, false
	}
	return -m.nx, -m.ny, cpx, cpy, d, true
}

func overlapHullChainDetailed(cur *hull, c *Chain) (nx, ny, px, py, depth float64, ok bool) {
	if c.Empty() {
		return 0, 0, 0, 0, 0, false
	}
	for i := range c.SegmentCount() {
		m, hit := chainSegmentManifold(c, i, cur, 0)
		if !hit {
			continue
		}
		cpx, cpy, d := hullManifoldDeepestPoint(&m)
		if d > depth {
			nx, ny, px, py, depth, ok = m.nx, m.ny, cpx, cpy, d, true
		}
	}
	return nx, ny, px, py, depth, ok
}

func (w *World) deepestSolidOverlapHit(
	body *Body,
	moverLayer, moverMask LayerMask,
	cur *hull,
	cfg slideConfig,
	grid TileGrid,
	extraRigid []*RigidBody,
	exclude []*Body,
) (sweepHit, bool) {
	mask := cfg.mask
	aMinX, aMinY, aMaxX, aMaxY := cur.bounds()
	var best sweepHit
	found := false

	consider := func(cand sweepHit) {
		if cand.pushDepth > best.pushDepth {
			cand.hit = true
			best = cand
			found = true
		}
	}

	if w != nil && mask&QueryBodies != 0 {
		for _, other := range w.Bodies {
			if other == nil || other == body || other.OneWay || other.Shape.Empty() || bodyExcluded(other, exclude) || w.IsCollisionIgnored(body, other) {
				continue
			}
			var svx, svy float64
			if isFinite32(other.VX) {
				svx = float64(other.VX)
			}
			if isFinite32(other.VY) {
				svy = float64(other.VY)
			}
			if other.Shape.Kind == ShapeCompound {
				if other.Shape.Compound == nil || !boundsOverlap(aMinX, aMinY, aMaxX, aMaxY, other.Shape.Bounds()) {
					continue
				}
				for i := range other.Shape.Compound.Children {
					c := other.Shape.Compound.Children[i]
					if c.Sensor || c.Shape.Empty() {
						continue
					}
					cl := childEffectiveLayer(c.Layer, other.Layer)
					cm := childEffectiveMask(c.Mask, other.Mask)
					if !layersInteract(moverLayer, moverMask, cl, cm) {
						continue
					}
					ls := c.LocalShape()
					if !boundsOverlap(aMinX, aMinY, aMaxX, aMaxY, ls.Bounds()) {
						continue
					}
					if nx, ny, px, py, depth, ok := overlapHullShapeDetailed(cur, ls); ok {
						consider(sweepHit{
							nx: nx, ny: ny, posX: px, posY: py, pushDepth: depth,
							body: other, surfVX: svx, surfVY: svy,
						})
					}
				}
				continue
			}
			if !layersInteract(moverLayer, moverMask, other.Layer, other.Mask) {
				continue
			}
			if !boundsOverlap(aMinX, aMinY, aMaxX, aMaxY, other.Shape.Bounds()) {
				continue
			}
			if nx, ny, px, py, depth, ok := overlapHullShapeDetailed(cur, other.Shape); ok {
				consider(sweepHit{
					nx: nx, ny: ny, posX: px, posY: py, pushDepth: depth,
					body: other, surfVX: svx, surfVY: svy,
				})
			}
		}
	}

	if mask&QueryBodies != 0 {
		checkRigid := func(rb *RigidBody) {
			if !slideAllowsRigidBody(rb, cfg) || rb.OneWay {
				return
			}
			if rb.Shape.Kind == ShapeCompound {
				ul, um := bodyAggregateLayers(rb)
				if !layersInteract(moverLayer, moverMask, ul, um) {
					return
				}
				children, px, py, ang, ok := rb.rigidCompoundChildren()
				if !ok {
					return
				}
				for i := range children {
					c := children[i]
					if c.Sensor || c.Shape.Empty() {
						continue
					}
					cl := childEffectiveLayer(c.Layer, rb.Layer)
					cm := childEffectiveMask(c.Mask, rb.Mask)
					if !layersInteract(moverLayer, moverMask, cl, cm) {
						continue
					}
					ws := c.WorldShape(float32(px), float32(py), float32(ang))
					if !boundsOverlap(aMinX, aMinY, aMaxX, aMaxY, ws.Bounds()) {
						continue
					}
					if nx, ny, cpx, cpy, depth, hit := overlapHullShapeDetailed(cur, ws); hit {
						svx, svy := rigidColliderVelocityAt(rb, cpx, cpy)
						consider(sweepHit{
							nx: nx, ny: ny, posX: cpx, posY: cpy, pushDepth: depth,
							rigid: rb, surfVX: svx, surfVY: svy,
						})
					}
				}
				return
			}
			if !layersInteract(moverLayer, moverMask, rb.Layer, rb.Mask) {
				return
			}
			if rb.Shape.Kind == ShapeChain {
				ch := staticRigidChain(rb)
				if ch == nil || !boundsOverlap(aMinX, aMinY, aMaxX, aMaxY, ch.Bounds()) {
					return
				}
				if nx, ny, cpx, cpy, depth, ok := overlapHullChainDetailed(cur, ch); ok {
					svx, svy := rigidColliderVelocityAt(rb, cpx, cpy)
					consider(sweepHit{
						nx: nx, ny: ny, posX: cpx, posY: cpy, pushDepth: depth,
						rigid: rb, surfVX: svx, surfVY: svy,
					})
				}
				return
			}
			hb, ok := staticRigidHull(rb)
			if !ok {
				return
			}
			bMinX, bMinY, bMaxX, bMaxY := hb.bounds()
			if bMaxX < aMinX || aMaxX < bMinX || bMaxY < aMinY || aMaxY < bMinY {
				return
			}
			m := collideHulls(cur, &hb)
			if m.count > 0 {
				if cpx, cpy, d := hullManifoldDeepestPoint(&m); d > 0 {
					svx, svy := rigidColliderVelocityAt(rb, cpx, cpy)
					consider(sweepHit{
						nx: -m.nx, ny: -m.ny, posX: cpx, posY: cpy, pushDepth: d,
						rigid: rb, surfVX: svx, surfVY: svy,
					})
				}
			}
		}
		if w != nil && w.RigidWorld != nil {
			for _, rb := range w.RigidWorld.Bodies {
				checkRigid(rb)
			}
		}
		for _, rb := range extraRigid {
			checkRigid(rb)
		}
	}

	if mask&QueryTiles != 0 {
		checkTileGrid := func(g TileGrid, fbLayer, fbMask LayerMask) {
			if g == nil {
				return
			}
			cellLayers, hasCellLayers := g.(TileGridCellLayers)
			if !hasCellLayers {
				gl, gm := tileGridLayers(g, fbLayer, fbMask)
				if !layersInteract(moverLayer, moverMask, gl, gm) {
					return
				}
			}
			tileW, tileH := g.TileSize()
			cols, rows := g.GridSize()
			if tileW <= 0 || tileH <= 0 || cols <= 0 || rows <= 0 {
				return
			}
			surfaceGrid, hasSurface := g.(TileGridSurface)
			tw, th := float64(tileW), float64(tileH)
			ox, oy := tileGridOrigin(g)
			minCol := max(0, int(math.Floor((aMinX-ox)/tw)))
			maxCol := min(cols-1, int(math.Ceil((aMaxX-ox)/tw))-1)
			minRow := max(0, int(math.Floor((aMinY-oy)/th)))
			maxRow := min(rows-1, int(math.Ceil((aMaxY-oy)/th))-1)
			for row := minRow; row <= maxRow; row++ {
				for col := minCol; col <= maxCol; col++ {
					if hasCellLayers {
						cl, cm := cellLayers.TileLayersAt(col, row)
						if !layersInteract(moverLayer, moverMask, cl, cm) {
							continue
						}
					}
					flags := g.TileFlagsAt(col, row)
					if flags&TileSolid == 0 {
						continue
					}
					tb := Box{
						X: float32(ox + float64(float64(col)*tw)),
						Y: float32(oy + float64(float64(row)*th)),
						W: tileW,
						H: tileH,
					}
					hb := boxHull(tb)
					m := collideHulls(cur, &hb)
					if m.count == 0 {
						continue
					}
					cpx, cpy, d := hullManifoldDeepestPoint(&m)
					if d <= 0 {
						continue
					}
					nx, ny, ok := clampTileNormal(g, cellLayers, moverLayer, moverMask, col, row, cols, rows, -m.nx, -m.ny)
					if !ok {
						continue
					}
					var surf TileSurface
					var svx, svy float64
					if hasSurface {
						surf = surfaceGrid.TileSurfaceAt(col, row)
						if tileSurfaceHasVelocity(surf) {
							cx := ox + float64((float64(col)+0.5)*tw)
							cy := oy + float64((float64(row)+0.5)*th)
							svx, svy = tileSurfaceVelocityAt(surf, cpx, cpy, cx, cy)
						}
					}
					consider(sweepHit{
						nx: nx, ny: ny, posX: cpx, posY: cpy, pushDepth: d,
						tile: true, col: col, row: row, tileFlags: flags,
						tileSurface: surf, surfVX: svx, surfVY: svy,
					})
				}
			}
		}
		if grid != nil {
			var fbLayer, fbMask LayerMask
			if w != nil {
				fbLayer, fbMask = w.TileLayer, w.TileMask
			}
			checkTileGrid(grid, fbLayer, fbMask)
		}
		if w != nil {
			for _, g := range w.TileLayers {
				checkTileGrid(g, 0, 0)
			}
		}
	}

	return best, found
}
