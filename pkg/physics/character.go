package physics

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
	"github.com/nsgo-dev/nsgo/core"
)

// DefaultMaxSlopeAngle is the default maximum walkable slope angle (45 degrees in radians).
const DefaultMaxSlopeAngle float32 = math.Pi / 4

// Slope is a line segment representing a ramp or slanted surface for CharacterBody movement.
// The walkable side is the upward-facing normal (NormalY <= 0 in screen coordinates).
type Slope struct {
	A, B core.Point
}

func (s Slope) ordered() (ax, ay, bx, by float64, ok bool) {
	ax, ay = float64(s.A.X), float64(s.A.Y)
	bx, by = float64(s.B.X), float64(s.B.Y)
	if ax == bx && ay == by {
		return 0, 0, 0, 0, false
	}
	if ax > bx || (ax == bx && ay > by) {
		ax, ay, bx, by = bx, by, ax, ay
	}
	return ax, ay, bx, by, true
}

// Angle returns the slope inclination from horizontal in radians, in [0, math.Pi/2].
func (s Slope) Angle() float32 {
	ax, ay, bx, by, ok := s.ordered()
	if !ok {
		return 0
	}
	return float32(detmath.Atan2(math.Abs(by-ay), bx-ax))
}

// Normal returns the upward-facing unit surface normal of s (NormalY <= 0).
func (s Slope) Normal() core.Point {
	ax, ay, bx, by, ok := s.ordered()
	if !ok {
		return core.Point{X: 0, Y: -1}
	}
	dx := bx - ax
	dy := by - ay
	length := detmath.Hypot(dx, dy)
	if length == 0 {
		return core.Point{X: 0, Y: -1}
	}
	// Tangent is (dx, dy)/L with dx >= 0; rotating 90 deg counter-clockwise in screen space
	// (X right, Y down) gives (dy, -dx)/L whose Y component is <= 0 (pointing up).
	return core.Point{
		X: core.Points(dy / length),
		Y: core.Points(-dx / length),
	}
}

func slopeYAt(ax, ay, bx, by, x float64) float64 {
	dx := bx - ax
	if dx == 0 {
		return min(ay, by)
	}
	t := (x - ax) / dx
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	return ay + float64(t*(by-ay))
}

// MovingPlatform is a kinematic platform body with its per-step linear displacement (DeltaX, DeltaY)
// and optional clockwise rotation DeltaAngle (in radians, in NSGo's +X right, +Y down screen space)
// about the start-of-step world-space pivot (PivotX, PivotY).
// Callers update the platform's Body pose and record its per-step motion in DeltaX, DeltaY, DeltaAngle,
// PivotX, and PivotY (or call Move for pure linear motion) before stepping CharacterBody.Move.
type MovingPlatform struct {
	Body           *Body
	DeltaX, DeltaY float32
	// DeltaAngle is the platform's per-step clockwise rotation in radians about (PivotX, PivotY).
	DeltaAngle float32
	// PivotX and PivotY specify the world-space rotation pivot for DeltaAngle at the start of the step
	// (before linear DeltaX, DeltaY translation).
	PivotX, PivotY float32
	OneWay         bool
}

// Move records (dx, dy) as the platform's per-step linear displacement, clears DeltaAngle,
// and translates Body accordingly.
func (p *MovingPlatform) Move(dx, dy float32) {
	if p == nil {
		return
	}
	p.DeltaX = dx
	p.DeltaY = dy
	p.DeltaAngle = 0
	if p.Body != nil {
		p.Body.Translate(dx, dy)
	}
}

// CharacterBody wraps a Body with kinematic platformer movement supporting tiles,
// walkable and steep slopes, downhill snapping, and moving platforms.
type CharacterBody struct {
	Body *Body
	// MaxSlopeAngle is the steepest walkable slope angle in radians.
	// Values <= 0 default to DefaultMaxSlopeAngle (45 degrees).
	MaxSlopeAngle float32
	// SnapDist is the maximum downward distance to snap onto a walkable slope while walking downhill, or onto a tile top when walking off the lower end of a slope.
	SnapDist float32
	// Grounded reports whether the character is supported by a tile, walkable slope, or platform.
	Grounded bool
	// GroundNormal is the unit surface normal of the ground supporting the character, or zero when airborne.
	GroundNormal core.Point
	// Riding is the MovingPlatform currently carrying the character, or nil.
	Riding *MovingPlatform
	// PlatformVelocity is the world-space velocity of the moving platform, conveyor, or kinematic rigid body
	// carrying the character during the most recent Move or MoveWorld call.
	PlatformVelocity core.Point
	// MoveOptions optionally configures slope stability (FloorStopOnSlope, FloorConstantSpeed, FloorBlockOnWall),
	// SafeMargin, PlatformOnLeave, and RigidBody interaction (CollideKinematicRigid, PushDynamicRigid,
	// MaxPushImpulse, PushMassRatio, ExcludeRigidBodies) for Move and MoveWorld. Zero value preserves legacy behavior.
	MoveOptions MoveOptions
	// World is an optional physics World whose GravityX/GravityY and Triggers
	// override gravity and damping for this character during Move.
	World *World
	// GravityScale multiplies the effective gravity applied when World is set.
	// NewCharacterBody initializes it to 1; on a zero-initialized CharacterBody
	// literal it defaults to 1 unless SetGravityScale(0) is called.
	GravityScale float32

	gravityScaleSet bool
	contactsBuf     []TileContact
	collisionsBuf   []SlideCollision
	excludeBuf      []*Body
}

// NewCharacterBody returns a CharacterBody wrapping body with DefaultMaxSlopeAngle and a default SnapDist of 8.
func NewCharacterBody(body *Body) *CharacterBody {
	return &CharacterBody{
		Body:            body,
		MaxSlopeAngle:   DefaultMaxSlopeAngle,
		SnapDist:        8,
		GravityScale:    1,
		gravityScaleSet: true,
	}
}

// EffectiveGravity returns the scaled gravity acceleration acting on c from
// c.World and any overlapping Triggers, or (0, 0) when c.World is nil.
func (c *CharacterBody) EffectiveGravity() (gx, gy float32) {
	if c == nil || c.Body == nil || c.World == nil || c.Body.Shape.Empty() {
		return 0, 0
	}
	eff := c.World.AreaEffectAtShape(c.Body.Shape, c.Body.Layer, c.Body.Mask)
	scale := c.EffectiveGravityScale()
	return eff.GravityX * scale, eff.GravityY * scale
}

func (p *MovingPlatform) isOneWay() bool {
	return p != nil && (p.OneWay || (p.Body != nil && p.Body.OneWay))
}

func (c *CharacterBody) platformBodies(platforms []*MovingPlatform) []*Body {
	if len(platforms) == 0 && len(c.MoveOptions.Exclude) == 0 {
		return nil
	}
	clear(c.excludeBuf)
	out := c.excludeBuf[:0]
	for _, p := range platforms {
		if p != nil && p.Body != nil {
			out = append(out, p.Body)
		}
	}
	out = append(out, c.MoveOptions.Exclude...)
	c.excludeBuf = out
	return out
}

func finiteOrZero64(v float32) float64 {
	if !isFinite32(v) {
		return 0
	}
	return float64(v)
}

func moveOptionsHasCustom(o MoveOptions) bool {
	return o.Mode != MotionGrounded ||
		o.UpX != 0 || o.UpY != 0 ||
		o.FloorMaxAngle != 0 ||
		o.MaxSlides != 0 ||
		o.Mask != 0 ||
		len(o.RigidBodies) != 0 ||
		len(o.Exclude) != 0 ||
		len(o.ExcludeRigidBodies) != 0 ||
		o.FloorSnapLength != 0 ||
		o.FloorStopOnSlope ||
		o.FloorConstantSpeed ||
		o.FloorBlockOnWall ||
		o.PlatformOnLeave != PlatformLeaveDoNothing ||
		o.SafeMargin != 0 ||
		o.RecoveryAsCollision ||
		o.CollideKinematicRigid ||
		o.PushDynamicRigid ||
		o.MaxPushImpulse != 0 ||
		o.PushMassRatio != 0
}

// Move advances c by carrying it with any riding MovingPlatform and then moving by (Body.VX*dt, Body.VY*dt),
// resolving solid and one-way tiles, moving platforms, walkable slopes (up to MaxSlopeAngle),
// downhill slope snapping (up to SnapDist), and blocking steeper slopes.
// When c.World is non-nil, Move integrates effective gravity (world gravity combined
// with overlapping Trigger.Area overrides, scaled by GravityScale) along with area
// linear damping and fluid linear drag into Body.VX/Body.VY before moving, and also
// collides against bodies (including OneWay bodies) and static RigidBody colliders in c.World
// (using c.World.Tiles when grid is nil).
//
// The returned MoveResult.Contacts and MoveResult.Collisions slices reuse scratch storage owned by c
// and are overwritten by the next Move or MoveWorld call on c; copy them or call MoveInto to retain
// contacts across calls.
func (c *CharacterBody) Move(grid TileGrid, slopes []Slope, platforms []*MovingPlatform, dt time.Duration) MoveResult {
	if c == nil {
		return MoveResult{}
	}
	res := MoveResult{
		Contacts:   c.contactsBuf,
		Collisions: c.collisionsBuf,
	}
	c.MoveInto(grid, slopes, platforms, dt, &res)
	c.contactsBuf = res.Contacts
	c.collisionsBuf = res.Collisions
	return res
}

// MoveInto is like Move but writes its result into res, reusing the backing arrays of res.Contacts and
// res.Collisions so steady-state steps allocate nothing. When res is nil, c is moved and its flags are
// updated without recording contacts or collisions.
func (c *CharacterBody) MoveInto(grid TileGrid, slopes []Slope, platforms []*MovingPlatform, dt time.Duration, res *MoveResult) {
	if c == nil {
		resetMoveResult(res)
		return
	}
	if grid == nil && c.World != nil {
		grid = c.World.Tiles
	}
	c.moveInto(c.World, grid, slopes, platforms, dt, c.World != nil, res)
}

// MoveWorld advances c against world (its Bodies, Tiles, and static RigidBody colliders in
// world.RigidWorld) together with slopes and platforms. Area gravity and damping are applied
// only when c.World is set, so callers such as platformer.Controller that integrate their own
// gravity can pass a World without double-applying gravity.
//
// The returned MoveResult.Contacts and MoveResult.Collisions slices reuse scratch storage owned by c
// and are overwritten by the next Move or MoveWorld call on c; copy them or call MoveWorldInto to retain
// contacts across calls.
func (c *CharacterBody) MoveWorld(world *World, slopes []Slope, platforms []*MovingPlatform, dt time.Duration) MoveResult {
	if c == nil {
		return MoveResult{}
	}
	res := MoveResult{
		Contacts:   c.contactsBuf,
		Collisions: c.collisionsBuf,
	}
	c.MoveWorldInto(world, slopes, platforms, dt, &res)
	c.contactsBuf = res.Contacts
	c.collisionsBuf = res.Collisions
	return res
}

// MoveWorldInto is like MoveWorld but writes its result into res, reusing the backing arrays of
// res.Contacts and res.Collisions so steady-state steps allocate nothing. When res is nil, c is moved
// and its flags are updated without recording contacts or collisions.
func (c *CharacterBody) MoveWorldInto(world *World, slopes []Slope, platforms []*MovingPlatform, dt time.Duration, res *MoveResult) {
	if c == nil {
		resetMoveResult(res)
		return
	}
	var grid TileGrid
	if world != nil {
		grid = world.Tiles
	}
	c.moveInto(world, grid, slopes, platforms, dt, c.World != nil, res)
}

func resetMoveResult(res *MoveResult) ([]TileContact, []SlideCollision) {
	if res == nil {
		return nil, nil
	}
	clear(res.Collisions)
	contacts := res.Contacts[:0]
	collisions := res.Collisions[:0]
	*res = MoveResult{
		Contacts:   contacts,
		Collisions: collisions,
	}
	return contacts, collisions
}

func (c *CharacterBody) moveInto(world *World, grid TileGrid, slopes []Slope, platforms []*MovingPlatform, dt time.Duration, applyWorldArea bool, res *MoveResult) {
	contacts, collisions := resetMoveResult(res)
	record := res != nil
	if c == nil || c.Body == nil {
		return
	}
	b := c.Body
	wasGrounded := c.Grounded
	prevNormal := c.GroundNormal
	prevRiding := c.Riding
	prevPlatformVX := float64(b.lastPlatformVX)
	prevPlatformVY := float64(b.lastPlatformVY)

	c.Grounded = false
	c.GroundNormal = core.Point{}
	c.Riding = nil
	c.PlatformVelocity = core.Point{}
	b.Grounded = false
	b.OnCeiling = false
	b.OnLeftWall = false
	b.OnRightWall = false

	if b.Shape.Empty() || dt <= 0 {
		return
	}

	secs := dt.Seconds()
	if applyWorldArea && c.World != nil && !math.IsNaN(secs) && !math.IsInf(secs, 0) && secs > 0 {
		eff := c.World.AreaEffectAtShape(b.Shape, b.Layer, b.Mask)
		gScale := float64(c.EffectiveGravityScale())
		vx := float64(b.VX) + float64(float64(float64(eff.GravityX)*gScale)*secs)
		vy := float64(b.VY) + float64(float64(float64(eff.GravityY)*gScale)*secs)
		if eff.FluidLinearDrag > 0 {
			fvx, fvy := float64(eff.FluidVelX), float64(eff.FluidVelY)
			factor := 1.0 / (1.0 + float64(float64(eff.FluidLinearDrag)*secs))
			vx = fvx + float64((vx-fvx)*factor)
			vy = fvy + float64((vy-fvy)*factor)
		}
		if eff.HasLinearDamping && eff.LinearDamping > 0 {
			factor := 1.0 / (1.0 + float64(float64(eff.LinearDamping)*secs))
			vx *= factor
			vy *= factor
		}
		b.VX = float32(vx)
		b.VY = float32(vy)
	}

	exclude := c.platformBodies(platforms)
	hasWorldColliders := world.worldHasBodyCollidersWith(b, exclude, c.MoveOptions)

	// Fast path: when using World body/rigid colliders (or a World with custom MoveOptions)
	// and no separate slopes or moving platforms, sweep the body's full shape directly with World.MoveAndSlide.
	if (hasWorldColliders || (world != nil && moveOptionsHasCustom(c.MoveOptions))) && len(slopes) == 0 && len(platforms) == 0 {
		opts := c.MoveOptions
		if opts.FloorMaxAngle <= 0 {
			opts.FloorMaxAngle = c.MaxSlopeAngle
		}
		opts.Exclude = exclude
		cfg := resolveSlideConfig(opts)
		preVUp := float64(float64(b.VX)*cfg.upX) + float64(float64(b.VY)*cfg.upY)
		jumped := cfg.mode != MotionFloating && preVUp > 0
		// Restore Grounded state for moveAndSlideCore so FloorSnapLength, FloorConstantSpeed,
		// FloorBlockOnWall, and PlatformOnLeave see the pre-step grounded state.
		b.Grounded = wasGrounded
		slideRes := SlideResult{Collisions: collisions}
		world.moveAndSlideCore(b, dt, opts, grid, &slideRes, record)
		c.Grounded = slideRes.OnFloor
		c.GroundNormal = slideRes.FloorNormal
		c.PlatformVelocity = slideRes.PlatformVelocity
		postVUp := float64(float64(b.VX)*cfg.upX) + float64(float64(b.VY)*cfg.upY)
		leftPlatform := wasGrounded && !c.Grounded && opts.PlatformOnLeave != PlatformLeaveDoNothing && (prevPlatformVX != 0 || prevPlatformVY != 0)
		if !jumped && !leftPlatform && postVUp <= 0 && !c.Grounded && cfg.mode != MotionFloating {
			if cur, ok := shapeHull(b.Shape); ok && cur.hasArea() {
				probeCfg := cfg
				probeCfg.noPush = true
				if nx, ny, ok := world.checkFloorRest(b, &cur, 1e-3, probeCfg, grid, opts.RigidBodies, exclude); ok {
					c.Grounded = true
					c.GroundNormal = core.Point{X: core.Points(nx), Y: core.Points(ny)}
					b.Grounded = true
					if postVUp < 0 {
						b.VX = float32(float64(b.VX) - float64(postVUp*cfg.upX))
						b.VY = float32(float64(b.VY) - float64(postVUp*cfg.upY))
					}
				}
			}
		}
		if record {
			for _, col := range slideRes.Collisions {
				if col.Tile {
					contacts = append(contacts, TileContact{
						Col:     col.Col,
						Row:     col.Row,
						Flags:   col.TileFlags,
						NormalX: col.NormalX,
						NormalY: col.NormalY,
						Surface: col.TileSurface,
					})
				}
			}
			res.Contacts = contacts
			res.Collisions = slideRes.Collisions
			res.Grounded = c.Grounded
			res.OnWall = slideRes.OnWall
			res.OnCeiling = slideRes.OnCeiling
			res.OnLeftWall = slideRes.OnLeftWall
			res.OnRightWall = slideRes.OnRightWall
			res.PlatformVelocity = c.PlatformVelocity
		}
		return
	}

	jumped := b.VY < 0
	appliedLeave := false
	if wasGrounded && jumped && c.MoveOptions.PlatformOnLeave != PlatformLeaveDoNothing && (prevPlatformVX != 0 || prevPlatformVY != 0) {
		lvx, lvy := platformLeaveVel(prevPlatformVX, prevPlatformVY, c.MoveOptions.PlatformOnLeave, 0, -1)
		if lvx != 0 || lvy != 0 {
			b.VX = float32(float64(b.VX) + lvx)
			b.VY = float32(float64(b.VY) + lvy)
		}
		appliedLeave = true
		b.lastPlatformVX = 0
		b.lastPlatformVY = 0
	}

	maxSlope := float64(c.MaxSlopeAngle)
	if maxSlope <= 0 {
		maxSlope = float64(DefaultMaxSlopeAngle)
	}
	snapDist := float64(c.SnapDist)
	if snapDist < 0 {
		snapDist = 0
	}

	var hasGrid bool
	var tw, th, ox, oy float64
	var cols, rows int
	if grid != nil {
		tileW, tileH := grid.TileSize()
		gc, gr := grid.GridSize()
		if tileW > 0 && tileH > 0 && gc > 0 && gr > 0 {
			hasGrid = true
			tw, th = float64(tileW), float64(tileH)
			ox, oy = tileGridOrigin(grid)
			cols, rows = gc, gr
		}
	}

	box := b.Shape.Bounds()
	x, y := float64(box.X), float64(box.Y)
	w, h := float64(box.W), float64(box.H)
	startX, startY := x, y
	baseHull, hasBaseHull := shapeHull(b.Shape)
	if !baseHull.hasArea() {
		hasBaseHull = false
	}
	bodySlideOpts := c.MoveOptions
	bodySlideOpts.FloorMaxAngle = float32(maxSlope)
	bodySlideOpts.Mask = QueryBodies
	bodySlideOpts.Exclude = exclude
	bodySlideCfg := resolveSlideConfig(bodySlideOpts)

	var onWall bool
	var worldCarry slideFloorCarry
	var worldPlatVel core.Point
	addContact := func(tc TileContact) {
		if !record {
			return
		}
		contacts = appendUniqueTileContact(contacts, tc)
	}

	sweepWorldBodies := func(dx, dy float64) (float64, float64, SlideResult, bool) {
		if !hasWorldColliders || !hasBaseHull || (dx == 0 && dy == 0) {
			return dx, dy, SlideResult{}, false
		}
		cur := translateHull(&baseHull, x-startX, y-startY)
		sres := SlideResult{Collisions: collisions}
		var bodyCarry slideFloorCarry
		ox, oy, _, _, hitAny, _ := world.sweepAndSlideWithCarry(b, &cur, dx, dy, float64(b.VX), float64(b.VY), secs, wasGrounded, bodySlideCfg, nil, bodySlideOpts.RigidBodies, exclude, &sres, record, &bodyCarry)
		worldCarry.depenX += bodyCarry.depenX
		worldCarry.depenY += bodyCarry.depenY
		if bodyCarry.has && (bodyCarry.vx != 0 || bodyCarry.vy != 0) && !math.IsNaN(bodyCarry.vx) && !math.IsInf(bodyCarry.vx, 0) && !math.IsNaN(bodyCarry.vy) && !math.IsInf(bodyCarry.vy, 0) {
			depenX, depenY := worldCarry.depenX, worldCarry.depenY
			worldCarry = bodyCarry
			worldCarry.remFrac = 1.0
			worldCarry.depenX, worldCarry.depenY = depenX, depenY
			worldPlatVel = core.Point{X: core.Points(bodyCarry.vx), Y: core.Points(bodyCarry.vy)}
		}
		collisions = sres.Collisions
		return ox, oy, sres, hitAny
	}

	resolveTilesX := func(dx float64) bool {
		if !hasGrid || dx == 0 {
			return false
		}
		yEps := spanEpsilon(y, h)
		minRow := max(0, int(math.Floor((y-oy+yEps)/th)))
		maxRow := min(rows-1, int(math.Ceil((y-oy+h-yEps)/th))-1)
		xEps := spanEpsilon(x, w)
		minCol := max(0, int(math.Floor((x-ox+xEps)/tw)))
		maxCol := min(cols-1, int(math.Ceil((x-ox+w-xEps)/tw))-1)
		if minRow > maxRow || minCol > maxCol {
			return false
		}
		if dx > 0 {
			hitCol := -1
			for col := minCol; col <= maxCol; col++ {
				for row := minRow; row <= maxRow; row++ {
					if flags := grid.TileFlagsAt(col, row); flags&TileSolid != 0 {
						hitCol = col
						addContact(TileContact{Col: col, Row: row, Flags: flags, NormalX: -1})
					}
				}
				if hitCol >= 0 {
					x = ox + float64(float64(hitCol)*tw) - w
					b.OnRightWall = true
					return true
				}
			}
		} else {
			hitCol := -1
			for col := maxCol; col >= minCol; col-- {
				for row := minRow; row <= maxRow; row++ {
					if flags := grid.TileFlagsAt(col, row); flags&TileSolid != 0 {
						hitCol = col
						addContact(TileContact{Col: col, Row: row, Flags: flags, NormalX: 1})
					}
				}
				if hitCol >= 0 {
					x = ox + float64(float64(hitCol+1)*tw)
					b.OnLeftWall = true
					return true
				}
			}
		}
		return false
	}

	resolveTilesY := func(prevBottom, dy float64) (hitFloor, hitCeil bool) {
		if !hasGrid || dy == 0 {
			return false, false
		}
		xEps := spanEpsilon(x, w)
		minCol := max(0, int(math.Floor((x-ox+xEps)/tw)))
		maxCol := min(cols-1, int(math.Ceil((x-ox+w-xEps)/tw))-1)
		yEps := spanEpsilon(y, h)
		minRow := max(0, int(math.Floor((y-oy+yEps)/th)))
		maxRow := min(rows-1, int(math.Ceil((y-oy+h-yEps)/th))-1)
		if minCol > maxCol || minRow > maxRow {
			return false, false
		}
		if dy > 0 {
			hitRow := -1
			for row := minRow; row <= maxRow; row++ {
				tileTop := oy + float64(float64(row)*th)
				oneWayEps := max(1e-4, float64(1e-5*math.Abs(tileTop)))
				for col := minCol; col <= maxCol; col++ {
					flags := grid.TileFlagsAt(col, row)
					solid := flags&TileSolid != 0
					oneWay := flags&TileOneWay != 0 && !b.OneWayDrop && prevBottom <= tileTop+oneWayEps
					if solid || oneWay {
						hitRow = row
						addContact(TileContact{Col: col, Row: row, Flags: flags, NormalY: -1})
					}
				}
				if hitRow >= 0 {
					y = oy + float64(float64(hitRow)*th) - h
					return true, false
				}
			}
		} else {
			hitRow := -1
			for row := maxRow; row >= minRow; row-- {
				for col := minCol; col <= maxCol; col++ {
					if flags := grid.TileFlagsAt(col, row); flags&TileSolid != 0 {
						hitRow = row
						addContact(TileContact{Col: col, Row: row, Flags: flags, NormalY: 1})
					}
				}
				if hitRow >= 0 {
					y = oy + float64(float64(hitRow+1)*th)
					b.OnCeiling = true
					return false, true
				}
			}
		}
		return false, false
	}

	overlapsSolidTile := func(tx, ty float64) bool {
		if hasGrid {
			xEps := spanEpsilon(tx, w)
			yEps := spanEpsilon(ty, h)
			minCol := max(0, int(math.Floor((tx-ox+xEps)/tw)))
			maxCol := min(cols-1, int(math.Ceil((tx-ox+w-xEps)/tw))-1)
			minRow := max(0, int(math.Floor((ty-oy+yEps)/th)))
			maxRow := min(rows-1, int(math.Ceil((ty-oy+h-yEps)/th))-1)
			for row := minRow; row <= maxRow; row++ {
				for col := minCol; col <= maxCol; col++ {
					if grid.TileFlagsAt(col, row)&TileSolid != 0 {
						return true
					}
				}
			}
		}
		if hasWorldColliders && hasBaseHull {
			cur := translateHull(&baseHull, tx-startX, ty-startY)
			if c, ok := world.deepestSolidOverlap(b, b.Layer, b.Mask, &cur, bodySlideCfg, nil, bodySlideOpts.RigidBodies, exclude); ok && c.depth > 1e-4 {
				return true
			}
		}
		return false
	}

	// 1. Carry character with the platform it was riding, unless jumping upward off it.
	var carriedPlatform *MovingPlatform
	if prevRiding != nil && prevRiding.Body != nil && !prevRiding.Body.Shape.Empty() && CanCollide(b, prevRiding.Body) {
		for _, p := range platforms {
			if p == prevRiding {
				carriedPlatform = p
				break
			}
		}
	}
	if carriedPlatform != nil && !jumped && b.VY >= 0 {
		cdx := finiteOrZero64(carriedPlatform.DeltaX)
		cdy := finiteOrZero64(carriedPlatform.DeltaY)
		dAngle := finiteOrZero64(carriedPlatform.DeltaAngle)
		if dAngle != 0 && isFinite32(carriedPlatform.PivotX) && isFinite32(carriedPlatform.PivotY) {
			footX := x + float64(w*0.5)
			footY := y + h
			rx := footX - float64(carriedPlatform.PivotX)
			ry := footY - float64(carriedPlatform.PivotY)
			sinA, cosA := detmath.Sincos(dAngle)
			rotRX := float64(rx*cosA) - float64(ry*sinA)
			rotRY := float64(rx*sinA) + float64(ry*cosA)
			cdx += rotRX - rx
			cdy += rotRY - ry
		}
		if !math.IsNaN(cdx) && !math.IsInf(cdx, 0) && cdx != 0 {
			mx, my, _, _ := sweepWorldBodies(cdx, 0)
			x += mx
			y += my
			resolveTilesX(cdx)
		}
		if !math.IsNaN(cdy) && !math.IsInf(cdy, 0) && cdy != 0 {
			prevBottom := y + h
			mx, my, _, _ := sweepWorldBodies(0, cdy)
			x += mx
			y += my
			resolveTilesY(prevBottom, cdy)
		}
	}

	// Handle platforms that swept into the character while not already riding them.
	for _, p := range platforms {
		if p == nil || p == carriedPlatform || p.Body == nil || p.Body == b || p.Body.Shape.Empty() {
			continue
		}
		if !CanCollide(b, p.Body) {
			continue
		}
		pb := p.Body.Bounds()
		pLeft, pTop := float64(pb.X), float64(pb.Y)
		pRight, pBottom := float64(pb.X+pb.W), float64(pb.Y+pb.H)
		xEps := spanEpsilon(x, w)
		yEps := spanEpsilon(y, h)
		pOneWay := p.isOneWay()

		// Rising platform catches character's feet.
		if p.DeltaY < 0 && x+w > pLeft+xEps && x < pRight-xEps {
			if !pOneWay || !b.OneWayDrop {
				prevPTop := pTop - float64(p.DeltaY)
				if y+h <= prevPTop+1e-3 && y+h > pTop {
					prevBottom := y + h
					y = pTop - h
					resolveTilesY(prevBottom, -1)
					c.Grounded = true
					c.GroundNormal = core.Point{X: 0, Y: -1}
					c.Riding = p
					if b.VY > 0 {
						b.VY = 0
					}
				}
			}
		}

		// Horizontally moving solid platform pushes character out.
		if !pOneWay && p.DeltaX != 0 && y+h > pTop+yEps && y < pBottom-yEps {
			if p.DeltaX > 0 {
				prevPRight := pRight - float64(p.DeltaX)
				if x >= prevPRight-1e-3 && x < pRight {
					x = pRight
					resolveTilesX(1)
				}
			} else {
				prevPLeft := pLeft - float64(p.DeltaX)
				if x+w <= prevPLeft+1e-3 && x+w > pLeft {
					x = pLeft - w
					resolveTilesX(-1)
				}
			}
		}
	}

	// 2. Subdivide character's own displacement to prevent tunneling through tiles, platforms, or slopes.
	totalDX := float64(b.VX) * secs
	totalDY := float64(b.VY) * secs
	if math.IsNaN(totalDX) || math.IsInf(totalDX, 0) {
		totalDX = 0
	}
	if math.IsNaN(totalDY) || math.IsInf(totalDY, 0) {
		totalDY = 0
	}
	if c.MoveOptions.FloorConstantSpeed && wasGrounded && b.VY >= 0 && prevNormal.X != 0 && prevNormal.Y < 0 {
		totalDX = float64(totalDX * math.Abs(float64(prevNormal.Y)))
	}

	steps := 1
	if hasGrid {
		if sx := int(math.Ceil(math.Abs(totalDX) / (tw * 0.5))); sx > steps {
			steps = sx
		}
		if sy := int(math.Ceil(math.Abs(totalDY) / (th * 0.5))); sy > steps {
			steps = sy
		}
	}
	if len(slopes) > 0 || len(platforms) > 0 {
		maxStepX := max(2.0, w*0.5)
		maxStepY := max(2.0, h*0.5)
		if sx := int(math.Ceil(math.Abs(totalDX) / maxStepX)); sx > steps {
			steps = sx
		}
		if sy := int(math.Ceil(math.Abs(totalDY) / maxStepY)); sy > steps {
			steps = sy
		}
	}

	stepDX := totalDX / float64(steps)
	stepDY := totalDY / float64(steps)
	const angleEps = 1e-5

	// climbSurface returns the highest walkable slope surface under the character at its current x that lies above its feet, which it reached by walking from prevX with its bottom at prevBottom rather than by jumping from below.
	climbSurface := func(prevX, prevBottom float64) (bestSurfY float64, bestNormal core.Point, climbed bool) {
		bestSurfY = math.Inf(1)
		for _, s := range slopes {
			ax, ay, bx, by, ok := s.ordered()
			if !ok || bx == ax {
				continue
			}
			angle := detmath.Atan2(math.Abs(by-ay), bx-ax)
			if angle > maxSlope+angleEps {
				continue
			}
			ovL := max(x, ax)
			ovR := min(x+w, bx)
			if ovL > ovR {
				continue
			}
			surfY := min(slopeYAt(ax, ay, bx, by, ovL), slopeYAt(ax, ay, bx, by, ovR))
			if y+h <= surfY+1e-5 {
				continue
			}
			// Verify character approached from on/above the slope rather than jumping from below.
			var refY float64
			switch {
			case prevX+w <= ax+1e-4:
				refY = ay
			case prevX >= bx-1e-4:
				refY = by
			default:
				pOvL := max(prevX, ax)
				pOvR := min(prevX+w, bx)
				refY = min(slopeYAt(ax, ay, bx, by, pOvL), slopeYAt(ax, ay, bx, by, pOvR))
			}
			climbTol := max(0.5, float64(math.Abs(x-prevX)*detmath.Tan(maxSlope))+0.5)
			if prevBottom <= refY+climbTol && surfY < bestSurfY {
				bestSurfY = surfY
				bestNormal = s.Normal()
				climbed = true
			}
		}
		return bestSurfY, bestNormal, climbed
	}

	for range steps {
		// 2a. Horizontal step.
		if stepDX != 0 {
			prevX := x
			prevY := y
			prevBottom := y + h
			x += stepDX

			// Lift the character onto a walkable slope it is climbing before testing tile walls, so the top of a slope that meets a solid cell's top is not mistaken for the cell's side.
			lifted := false
			var liftSurfY float64
			var liftNormal core.Point
			if b.VY >= 0 && len(slopes) > 0 {
				if surfY, normal, ok := climbSurface(prevX, prevBottom); ok && !overlapsSolidTile(x, surfY-h) {
					y = surfY - h
					lifted, liftSurfY, liftNormal = true, surfY, normal
				}
			}

			if hasWorldColliders && hasBaseHull {
				x = prevX
				mx, my, sres, hitAny := sweepWorldBodies(stepDX, 0)
				x += mx
				y += my
				if sres.OnLeftWall {
					b.OnLeftWall = true
					onWall = true
				}
				if sres.OnRightWall {
					b.OnRightWall = true
					onWall = true
				}
				if sres.OnWall {
					onWall = true
				}
				if sres.OnCeiling {
					b.OnCeiling = true
				}
				if sres.OnFloor {
					c.Grounded = true
					c.GroundNormal = sres.FloorNormal
					c.Riding = nil
					if b.VY > 0 {
						b.VY = 0
					}
					if stepDY > 0 {
						stepDY = 0
					}
				}
				if hitAny && !sres.OnFloor && math.Abs(mx) < math.Abs(stepDX)-1e-7 {
					b.VX = 0
					stepDX = 0
				}
			}

			if stepDX != 0 && resolveTilesX(stepDX) {
				b.VX = 0
				stepDX = 0
			}

			// Resolve horizontally against solid moving platforms.
			if stepDX != 0 {
				yEps := spanEpsilon(y, h)
				for _, p := range platforms {
					if p == nil || p.isOneWay() || p.Body == nil || p.Body == b || p.Body.Shape.Empty() {
						continue
					}
					if !CanCollide(b, p.Body) {
						continue
					}
					pb := p.Body.Bounds()
					pLeft, pTop := float64(pb.X), float64(pb.Y)
					pRight, pBottom := float64(pb.X+pb.W), float64(pb.Y+pb.H)
					if y+h <= pTop+yEps || y >= pBottom-yEps {
						continue
					}
					if stepDX > 0 && x+w > pLeft && prevX+w <= pLeft+1e-3 {
						x = pLeft - w
						b.OnRightWall = true
						b.VX = 0
						stepDX = 0
						break
					}
					if stepDX < 0 && x < pRight && prevX >= pRight-1e-3 {
						x = pRight
						b.OnLeftWall = true
						b.VX = 0
						stepDX = 0
						break
					}
				}
			}

			// Resolve horizontally against steep (unwalkable) slopes.
			if stepDX != 0 {
				for _, s := range slopes {
					ax, ay, bx, by, ok := s.ordered()
					if !ok {
						continue
					}
					angle := detmath.Atan2(math.Abs(by-ay), bx-ax)
					if angle <= maxSlope+angleEps {
						continue
					}
					minSY, maxSY := min(ay, by), max(ay, by)
					if y+h <= minSY+1e-4 || y >= maxSY-1e-4 {
						continue
					}
					if bx == ax {
						if stepDX > 0 && prevX+w <= ax+1e-3 && x+w > ax {
							x = ax - w
							b.OnRightWall = true
							b.VX = 0
							stepDX = 0
						} else if stepDX < 0 && prevX >= ax-1e-3 && x < ax {
							x = ax
							b.OnLeftWall = true
							b.VX = 0
							stepDX = 0
						}
						continue
					}
					ovL := max(x, ax)
					ovR := min(x+w, bx)
					if ovL > ovR {
						continue
					}
					surfY := min(slopeYAt(ax, ay, bx, by, ovL), slopeYAt(ax, ay, bx, by, ovR))
					bottom := y + h
					if bottom <= surfY+1e-4 {
						continue
					}
					t := (bottom - ay) / (by - ay)
					t = min(max(t, 0), 1)
					xHit := ax + float64(t*(bx-ax))
					if by < ay && stepDX > 0 && prevX+w <= xHit+1e-2 && x+w > xHit {
						x = xHit - w
						b.OnRightWall = true
						b.VX = 0
						stepDX = 0
					} else if by > ay && stepDX < 0 && prevX >= xHit-1e-2 && x < xHit {
						x = xHit
						b.OnLeftWall = true
						b.VX = 0
						stepDX = 0
					}
				}
			}

			// A step something blocked climbs nothing.
			if lifted && stepDX == 0 {
				y = prevY
				lifted = false
			}

			// Climb walkable slopes smoothly when not jumping upward.
			if b.VY >= 0 {
				bestSurfY, bestNormal, climbed := climbSurface(prevX, prevBottom)
				if !climbed && lifted {
					bestSurfY, bestNormal, climbed = liftSurfY, liftNormal, true
				}
				if climbed {
					newY := bestSurfY - h
					if overlapsSolidTile(x, newY) {
						// Blocked by ceiling while trying to climb slope: revert horizontal step.
						x = prevX
						y = prevY
						if stepDX > 0 {
							b.OnRightWall = true
						} else if stepDX < 0 {
							b.OnLeftWall = true
						}
						b.VX = 0
						stepDX = 0
					} else {
						y = newY
						c.Grounded = true
						c.GroundNormal = bestNormal
						c.Riding = nil
						if b.VY > 0 {
							b.VY = 0
						}
						if stepDY > 0 {
							stepDY = 0
						}
					}
				}
			}
		}

		// 2b. Vertical step.
		if stepDY != 0 {
			prevBottom := y + h
			prevTop := y
			hitWorldFloor := false
			if hasWorldColliders && hasBaseHull {
				mx, my, sres, _ := sweepWorldBodies(0, stepDY)
				x += mx
				y += my
				if sres.OnWall {
					onWall = true
					if sres.OnLeftWall {
						b.OnLeftWall = true
					}
					if sres.OnRightWall {
						b.OnRightWall = true
					}
				}
				if sres.OnFloor {
					c.Grounded = true
					c.GroundNormal = sres.FloorNormal
					c.Riding = nil
					b.VY = 0
					stepDY = 0
					hitWorldFloor = true
				} else if sres.OnCeiling {
					b.OnCeiling = true
					b.VY = 0
					stepDY = 0
				}
			} else {
				y += stepDY
			}

			hitFloor, hitCeil := resolveTilesY(prevBottom, stepDY)
			if hitFloor {
				c.Grounded = true
				c.GroundNormal = core.Point{X: 0, Y: -1}
				c.Riding = nil
				b.VY = 0
				stepDY = 0
			} else if hitCeil {
				b.VY = 0
				stepDY = 0
			}

			// Resolve vertically against moving platforms.
			xEps := spanEpsilon(x, w)
			if stepDY > 0 || ((hitFloor || hitWorldFloor) && totalDY > 0) {
				for _, p := range platforms {
					if p == nil || p.Body == nil || p.Body == b || p.Body.Shape.Empty() {
						continue
					}
					if !CanCollide(b, p.Body) {
						continue
					}
					pb := p.Body.Bounds()
					pLeft, pTop := float64(pb.X), float64(pb.Y)
					pRight := float64(pb.X + pb.W)
					if x+w <= pLeft+xEps || x >= pRight-xEps {
						continue
					}
					oneWayEps := max(1e-3, 1e-5*math.Abs(pTop))
					pOneWay := p.isOneWay()
					solid := !pOneWay
					oneWay := pOneWay && !b.OneWayDrop && prevBottom <= pTop+oneWayEps
					if (solid || oneWay) && prevBottom <= pTop+oneWayEps && y+h >= pTop-1e-4 {
						if pTop-h <= y+1e-4 {
							y = pTop - h
							c.Grounded = true
							c.GroundNormal = core.Point{X: 0, Y: -1}
							c.Riding = p
							b.VY = 0
							stepDY = 0
						}
					}
				}
			} else if stepDY < 0 {
				for _, p := range platforms {
					if p == nil || p.isOneWay() || p.Body == nil || p.Body == b || p.Body.Shape.Empty() {
						continue
					}
					if !CanCollide(b, p.Body) {
						continue
					}
					pb := p.Body.Bounds()
					pLeft, pRight := float64(pb.X), float64(pb.X+pb.W)
					pBottom := float64(pb.Y + pb.H)
					if x+w <= pLeft+xEps || x >= pRight-xEps {
						continue
					}
					if prevTop >= pBottom-1e-3 && y < pBottom {
						y = pBottom
						b.OnCeiling = true
						b.VY = 0
						stepDY = 0
					}
				}
			}

			// Resolve downward motion against slopes.
			if totalDY > 0 {
				for _, s := range slopes {
					ax, ay, bx, by, ok := s.ordered()
					if !ok || bx == ax {
						continue
					}
					ovL := max(x, ax)
					ovR := min(x+w, bx)
					if ovL > ovR {
						continue
					}
					yL := slopeYAt(ax, ay, bx, by, ovL)
					yR := slopeYAt(ax, ay, bx, by, ovR)
					surfY := min(yL, yR)
					maxY := max(yL, yR)
					angle := detmath.Atan2(math.Abs(by-ay), bx-ax)

					if angle <= maxSlope+angleEps {
						if prevBottom <= maxY+1e-2 && y+h >= surfY-1e-4 && surfY-h <= y+1e-4 {
							y = surfY - h
							c.Grounded = true
							c.GroundNormal = s.Normal()
							c.Riding = nil
							b.VY = 0
							stepDY = 0
						}
					} else if prevBottom <= maxY+1e-2 && y+h > surfY+1e-4 {
						// Falling onto a steep slope: push horizontally downhill without grounding.
						t := ((y + h) - ay) / (by - ay)
						t = min(max(t, 0), 1)
						xHit := ax + float64(t*(bx-ax))
						if by < ay {
							x = min(x, xHit-w)
						} else if by > ay {
							x = max(x, xHit)
						}
					}
				}
			}
		}

		if stepDX == 0 && stepDY == 0 {
			break
		}
	}

	// 3. Maintain ground contact when resting flush (e.g. VY == 0 on a moving platform)
	// and snap down onto walkable slopes while walking downhill.
	const restEps = 1e-3
	if !jumped && b.VY >= 0 && !c.Grounded {
		xEps := spanEpsilon(x, w)

		// 3a. Check resting flush on a moving platform (prioritize previous riding platform).
		checkPlatformRest := func(p *MovingPlatform) bool {
			if p == nil || p.Body == nil || p.Body == b || p.Body.Shape.Empty() {
				return false
			}
			if !CanCollide(b, p.Body) || (p.isOneWay() && b.OneWayDrop) {
				return false
			}
			pb := p.Body.Bounds()
			pLeft, pTop := float64(pb.X), float64(pb.Y)
			pRight := float64(pb.X + pb.W)
			if x+w <= pLeft+xEps || x >= pRight-xEps {
				return false
			}
			tol := restEps
			if p == carriedPlatform && p.DeltaAngle != 0 && isFinite32(p.DeltaAngle) {
				tol = max(restEps, 0.5)
			}
			if math.Abs((y+h)-pTop) <= tol {
				y = pTop - h
				c.Grounded = true
				c.GroundNormal = core.Point{X: 0, Y: -1}
				c.Riding = p
				b.VY = 0
				return true
			}
			return false
		}

		if !checkPlatformRest(carriedPlatform) {
			for _, p := range platforms {
				if p == carriedPlatform {
					continue
				}
				if checkPlatformRest(p) {
					break
				}
			}
		}

		// 3b. Check walkable slopes (resting flush or within SnapDist while walking downhill).
		if !c.Grounded && len(slopes) > 0 {
			snapLimit := restEps
			if wasGrounded && snapDist > snapLimit {
				snapLimit = snapDist
			}
			bestSurfY := math.Inf(1)
			var bestNormal core.Point
			snapped := false
			for _, s := range slopes {
				ax, ay, bx, by, ok := s.ordered()
				if !ok || bx == ax {
					continue
				}
				angle := detmath.Atan2(math.Abs(by-ay), bx-ax)
				if angle > maxSlope+angleEps {
					continue
				}
				ovL := max(x, ax)
				ovR := min(x+w, bx)
				if ovL > ovR {
					continue
				}
				surfY := min(slopeYAt(ax, ay, bx, by, ovL), slopeYAt(ax, ay, bx, by, ovR))
				gap := surfY - (y + h)
				if gap >= -restEps && gap <= snapLimit && surfY < bestSurfY {
					candY := surfY - h
					if !overlapsSolidTile(x, candY) {
						bestSurfY = surfY
						bestNormal = s.Normal()
						snapped = true
					}
				}
			}
			if snapped {
				y = bestSurfY - h
				c.Grounded = true
				c.GroundNormal = bestNormal
				c.Riding = nil
				b.VY = 0
			}
		}

		// 3c. Check resting flush on solid or one-way tiles, or, when the character walked off the end of a slope, snap down onto the tile top within SnapDist below it.
		if !c.Grounded && hasGrid {
			bottom := y + h
			tileSnap := restEps
			if wasGrounded && prevNormal.X != 0 && snapDist > tileSnap {
				tileSnap = snapDist
			}
			row := int(math.Ceil((bottom - oy - restEps) / th))
			if row >= 0 && row < rows {
				tileTop := oy + float64(float64(row)*th)
				if tileTop-bottom <= tileSnap {
					minCol := max(0, int(math.Floor((x-ox+xEps)/tw)))
					maxCol := min(cols-1, int(math.Ceil((x-ox+w-xEps)/tw))-1)
					for col := minCol; col <= maxCol; col++ {
						flags := grid.TileFlagsAt(col, row)
						if flags&TileSolid != 0 || (flags&TileOneWay != 0 && !b.OneWayDrop) {
							y = float64(tileTop) - h
							c.Grounded = true
							c.GroundNormal = core.Point{X: 0, Y: -1}
							b.VY = 0
							break
						}
					}
				}
			}
		}
		// 3d. Check resting flush on a world body or rigid body.
		if !c.Grounded && hasWorldColliders && hasBaseHull {
			cur := translateHull(&baseHull, x-startX, y-startY)
			probeCfg := bodySlideCfg
			probeCfg.noPush = true
			probeDist := restEps
			if wasGrounded && bodySlideOpts.FloorSnapLength > 0 && isFinite32(bodySlideOpts.FloorSnapLength) {
				probeDist = max(probeDist, float64(bodySlideOpts.FloorSnapLength))
			}
			if bodySlideCfg.collideKinematicRigid {
				probeCfg.maxSlides = 1
				var probeRes SlideResult
				var probeCarry slideFloorCarry
				px, py, _, _, _, _ := world.sweepAndSlideWithCarry(b, &cur, 0, probeDist, 0, 0, secs, false, probeCfg, nil, bodySlideOpts.RigidBodies, exclude, &probeRes, false, &probeCarry)
				if probeRes.OnFloor {
					x += px
					y += py
					c.Grounded = true
					c.GroundNormal = probeRes.FloorNormal
					b.VY = 0
					worldCarry.depenX += probeCarry.depenX
					worldCarry.depenY += probeCarry.depenY
					if probeCarry.has && (probeCarry.vx != 0 || probeCarry.vy != 0) && !math.IsNaN(probeCarry.vx) && !math.IsInf(probeCarry.vx, 0) && !math.IsNaN(probeCarry.vy) && !math.IsInf(probeCarry.vy, 0) {
						depenX, depenY := worldCarry.depenX, worldCarry.depenY
						worldCarry = probeCarry
						worldCarry.remFrac = 1.0
						worldCarry.depenX, worldCarry.depenY = depenX, depenY
						worldPlatVel = core.Point{X: core.Points(probeCarry.vx), Y: core.Points(probeCarry.vy)}
					}
				}
			} else if nx, ny, svx, svy, hitRB, ok := world.checkFloorRestCarry(b, &cur, restEps, probeCfg, nil, bodySlideOpts.RigidBodies, exclude); ok {
				c.Grounded = true
				c.GroundNormal = core.Point{X: core.Points(nx), Y: core.Points(ny)}
				b.VY = 0
				if (svx != 0 || svy != 0) && !math.IsNaN(svx) && !math.IsInf(svx, 0) && !math.IsNaN(svy) && !math.IsInf(svy, 0) {
					depenX, depenY := worldCarry.depenX, worldCarry.depenY
					worldCarry = slideFloorCarry{has: true, vx: svx, vy: svy, remFrac: 1.0, rigid: hitRB, depenX: depenX, depenY: depenY}
					worldPlatVel = core.Point{X: core.Points(svx), Y: core.Points(svy)}
				}
			}
		}
	}

	// 3e. Carry character with moving World.Body / kinematic RigidBody floor on the combined path.
	if c.Grounded && c.Riding == nil && !jumped && worldCarry.has && (worldCarry.vx != 0 || worldCarry.vy != 0) && secs > 0 && !math.IsNaN(secs) && !math.IsInf(secs, 0) {
		carryDX, carryDY := resolvePlatformCarryDelta(worldCarry, secs, c.GroundNormal)
		if (carryDX != 0 || carryDY != 0) && !math.IsNaN(carryDX) && !math.IsInf(carryDX, 0) && !math.IsNaN(carryDY) && !math.IsInf(carryDY, 0) {
			if hasWorldColliders && hasBaseHull {
				cur := translateHull(&baseHull, x-startX, y-startY)
				carryCfg := bodySlideCfg
				carryCfg.floorStopOnSlope = false
				carryCfg.floorConstantSpeed = false
				carryCfg.floorBlockOnWall = false
				carryCfg.noPush = true
				var carryRes SlideResult
				cOffX, cOffY, _, _, _, _ := world.sweepAndSlideWithCarry(b, &cur, carryDX, carryDY, 0, 0, secs, false, carryCfg, nil, bodySlideOpts.RigidBodies, exclude, &carryRes, false, nil)
				x += cOffX
				y += cOffY
				if carryRes.OnWall {
					onWall = true
				}
				if carryRes.OnLeftWall {
					b.OnLeftWall = true
				}
				if carryRes.OnRightWall {
					b.OnRightWall = true
				}
				if carryRes.OnCeiling {
					b.OnCeiling = true
				}
			} else {
				x += carryDX
				y += carryDY
			}
			if carryDX != 0 {
				resolveTilesX(carryDX)
			}
			if carryDY != 0 {
				resolveTilesY(y+h-carryDY, carryDY)
			}
		}
	}

	// 4. Write resolved position, platform velocity, PlatformOnLeave, and ground flags back to Body.
	if c.Riding != nil && secs > 0 && !math.IsNaN(secs) && !math.IsInf(secs, 0) {
		cdx := finiteOrZero64(c.Riding.DeltaX)
		cdy := finiteOrZero64(c.Riding.DeltaY)
		pvx := cdx / secs
		pvy := cdy / secs
		if dAngle := finiteOrZero64(c.Riding.DeltaAngle); dAngle != 0 && isFinite32(c.Riding.PivotX) && isFinite32(c.Riding.PivotY) {
			omega := dAngle / secs
			footX := x + float64(w*0.5)
			footY := y + h
			rx := footX - (float64(c.Riding.PivotX) + cdx)
			ry := footY - (float64(c.Riding.PivotY) + cdy)
			pvx -= float64(omega * ry)
			pvy += float64(omega * rx)
		}
		if !math.IsNaN(pvx) && !math.IsInf(pvx, 0) && !math.IsNaN(pvy) && !math.IsInf(pvy, 0) {
			c.PlatformVelocity = core.Point{X: core.Points(pvx), Y: core.Points(pvy)}
		}
	} else if c.Grounded && (worldPlatVel.X != 0 || worldPlatVel.Y != 0) {
		c.PlatformVelocity = worldPlatVel
	}

	if c.Grounded {
		b.lastPlatformVX = float32(c.PlatformVelocity.X)
		b.lastPlatformVY = float32(c.PlatformVelocity.Y)
	} else {
		if !appliedLeave && wasGrounded && c.MoveOptions.PlatformOnLeave != PlatformLeaveDoNothing && (prevPlatformVX != 0 || prevPlatformVY != 0) {
			lvx, lvy := platformLeaveVel(prevPlatformVX, prevPlatformVY, c.MoveOptions.PlatformOnLeave, 0, -1)
			b.VX = float32(float64(b.VX) + lvx)
			b.VY = float32(float64(b.VY) + lvy)
		}
		b.lastPlatformVX = 0
		b.lastPlatformVY = 0
	}

	switch b.Shape.Kind {
	case ShapeBox:
		b.Shape.Box.X = float32(x)
		b.Shape.Box.Y = float32(y)
	case ShapeCircle:
		b.Shape.Circle.X = float32(x + float64(b.Shape.Circle.R))
		b.Shape.Circle.Y = float32(y + float64(b.Shape.Circle.R))
	default:
		b.Shape = b.Shape.Translated(float32(x-float64(box.X)), float32(y-float64(box.Y)))
	}
	b.Grounded = c.Grounded

	if res != nil {
		res.Contacts = contacts
		res.Collisions = collisions
		res.Grounded = c.Grounded
		res.OnWall = onWall || b.OnLeftWall || b.OnRightWall
		res.OnCeiling = b.OnCeiling
		res.OnLeftWall = b.OnLeftWall
		res.OnRightWall = b.OnRightWall
		res.PlatformVelocity = c.PlatformVelocity
	}
}
