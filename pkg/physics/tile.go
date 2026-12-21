package physics

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// TileFlags marks how a tile cell participates in collision resolution and queries.
type TileFlags uint32

const (
	// TileSolid blocks movement from all four directions.
	TileSolid TileFlags = 1 << 0
	// TileOneWay blocks downward movement only when the body starts at or above the tile's top edge, unless Body.OneWayDrop is set.
	TileOneWay TileFlags = 1 << 1
)

// TileGrid exposes a regular grid of collision tiles to physics resolution and queries without depending on a specific tilemap type.
type TileGrid interface {
	// TileSize returns the width and height of one tile in world coordinates.
	TileSize() (width, height float32)
	// GridSize returns the number of columns and rows in the grid.
	GridSize() (cols, rows int)
	// TileFlagsAt returns the collision flags of the tile at (col, row), or 0 when out of bounds or empty.
	TileFlagsAt(col, row int) TileFlags
}

// TileGridOrigin is an optional interface a TileGrid may implement to place cell (0, 0)
// at a non-zero world-space origin (x, y) instead of (0, 0).
//
// When implemented, cell (col, row) occupies
// [x + col*tileW, x + (col+1)*tileW) × [y + row*tileH, y + (row+1)*tileH),
// and GridSize still gives the valid cell index span [0, cols) × [0, rows).
type TileGridOrigin interface {
	GridOrigin() (x, y float32)
}

// TileSurface describes per-tile physical surface properties for one cell of a TileGrid:
// friction and restitution overrides, an optional material identifier/path, and a constant
// linear and angular surface velocity (for example a conveyor belt or rotating turntable).
type TileSurface struct {
	// Friction overrides the tile grid's default friction when HasFriction is true.
	Friction    float32
	HasFriction bool
	// Restitution overrides the tile grid's default restitution when HasRestitution is true.
	Restitution    float32
	HasRestitution bool
	// VelocityX and VelocityY give the constant linear surface velocity in world units per second.
	VelocityX float32
	VelocityY float32
	// AngularVelocity gives the constant angular surface velocity in radians per second about the tile center.
	AngularVelocity float32
	// Material optionally carries the material identifier or file path (such as "materials/ice.physics.yaml").
	Material string
}

// TileGridLayers is an optional interface a TileGrid may implement to declare its collision
// layer and filter mask (zero defaults to LayerAll).
type TileGridLayers interface {
	TileLayers() (layer, mask LayerMask)
}

// TileGridCellLayers is an optional interface a TileGrid may implement to provide per-cell
// collision layers and masks. When implemented, non-zero cell layers/masks override grid-level
// layers for that cell; zero values default to LayerAll.
type TileGridCellLayers interface {
	TileLayersAt(col, row int) (layer, mask LayerMask)
}

// TileGridSurface is an optional interface a TileGrid may implement to provide per-cell
// material properties and constant surface velocity.
type TileGridSurface interface {
	TileSurfaceAt(col, row int) TileSurface
}

func tileGridOrigin(grid TileGrid) (float64, float64) {
	if og, ok := grid.(TileGridOrigin); ok {
		x, y := og.GridOrigin()
		return float64(x), float64(y)
	}
	return 0, 0
}

func tileGridLayers(grid TileGrid, fallbackLayer, fallbackMask LayerMask) (LayerMask, LayerMask) {
	layer, mask := fallbackLayer, fallbackMask
	if gl, ok := grid.(TileGridLayers); ok {
		glayer, gmask := gl.TileLayers()
		if layer == 0 {
			layer = glayer
		}
		if mask == 0 {
			mask = gmask
		}
	}
	return layer, mask
}

func tileCellAllows(grid TileGrid, col, row int, bodyLayer, bodyMask LayerMask) bool {
	if cl, ok := grid.(TileGridCellLayers); ok {
		layer, mask := cl.TileLayersAt(col, row)
		return layersInteract(bodyLayer, bodyMask, layer, mask)
	}
	return true
}

func tileSurfaceAt(grid TileGrid, col, row int) TileSurface {
	if gs, ok := grid.(TileGridSurface); ok {
		return gs.TileSurfaceAt(col, row)
	}
	return TileSurface{}
}

func tileSurfaceHasVelocity(s TileSurface) bool {
	return (s.VelocityX != 0 && isFinite32(s.VelocityX)) ||
		(s.VelocityY != 0 && isFinite32(s.VelocityY)) ||
		(s.AngularVelocity != 0 && isFinite32(s.AngularVelocity))
}

// tileSurfaceVelocityAt computes the world-space velocity of a tile surface at point (px, py)
// given the tile's center (cx, cy). Non-finite components are treated as zero.
func tileSurfaceVelocityAt(s TileSurface, px, py, cx, cy float64) (float64, float64) {
	var vx, vy float64
	if isFinite32(s.VelocityX) {
		vx = float64(s.VelocityX)
	}
	if isFinite32(s.VelocityY) {
		vy = float64(s.VelocityY)
	}
	if s.AngularVelocity != 0 && isFinite32(s.AngularVelocity) {
		w := float64(s.AngularVelocity)
		rx := px - cx
		ry := py - cy
		vx -= float64(w * ry)
		vy += float64(w * rx)
	}
	if math.IsNaN(vx) || math.IsInf(vx, 0) || math.IsNaN(vy) || math.IsInf(vy, 0) {
		return 0, 0
	}
	return vx, vy
}

// Grid is a row-major TileGrid backed by a flat slice of TileFlags.
type Grid struct {
	Cols, Rows            int
	TileWidth, TileHeight float32
	// OriginX and OriginY place cell (0, 0)'s top-left corner in world coordinates.
	OriginX, OriginY float32
	Cells            []TileFlags
}

// GridOrigin returns the world-space origin of cell (0, 0).
func (g *Grid) GridOrigin() (x, y float32) {
	return g.OriginX, g.OriginY
}

// NewGrid returns a Grid with cols columns and rows rows of tiles sized tileWidth by tileHeight.
func NewGrid(cols, rows int, tileWidth, tileHeight float32) *Grid {
	if cols < 0 {
		cols = 0
	}
	if rows < 0 {
		rows = 0
	}
	return &Grid{
		Cols:       cols,
		Rows:       rows,
		TileWidth:  tileWidth,
		TileHeight: tileHeight,
		Cells:      make([]TileFlags, cols*rows),
	}
}

// TileSize returns the tile width and height.
func (g *Grid) TileSize() (width, height float32) {
	return g.TileWidth, g.TileHeight
}

// GridSize returns the grid dimensions in tiles.
func (g *Grid) GridSize() (cols, rows int) {
	return g.Cols, g.Rows
}

// TileFlagsAt returns the flags at (col, row), or 0 when out of bounds.
func (g *Grid) TileFlagsAt(col, row int) TileFlags {
	if col < 0 || row < 0 || col >= g.Cols || row >= g.Rows {
		return 0
	}
	idx := row*g.Cols + col
	if idx < 0 || idx >= len(g.Cells) {
		return 0
	}
	return g.Cells[idx]
}

// Set writes flags to (col, row), ignoring coordinates outside the grid.
func (g *Grid) Set(col, row int, flags TileFlags) {
	if col < 0 || row < 0 || col >= g.Cols || row >= g.Rows {
		return
	}
	need := g.Cols * g.Rows
	if len(g.Cells) < need {
		cells := make([]TileFlags, need)
		copy(cells, g.Cells)
		g.Cells = cells
	}
	g.Cells[row*g.Cols+col] = flags
}

// FillRect sets flags on all cells in the rectangle [col, col+w) x [row, row+h).
func (g *Grid) FillRect(col, row, w, h int, flags TileFlags) {
	for r := row; r < row+h; r++ {
		for c := col; c < col+w; c++ {
			g.Set(c, r, flags)
		}
	}
}

// Body is a movable physics shape with velocity, collision filtering and tile contact state.
type Body struct {
	ID       int
	Tag      string
	Shape    Shape
	VX, VY   float32
	Layer    LayerMask
	Mask     LayerMask
	Grounded bool
	// OnCeiling, OnLeftWall and OnRightWall report contacts from the last MoveAndSlide, World.MoveAndSlide or CharacterBody.Move call.
	OnCeiling   bool
	OnLeftWall  bool
	OnRightWall bool
	// OneWay marks this body as a one-way platform collider: during World.MoveAndSlide (and CharacterBody.Move when using a World), it blocks movement only from the front of its blocking normal (OneWayNormalX/Y, defaulting to MoveOptions.Up) when the moving body starts outside (or within OneWayMargin) on that side and does not have OneWayDrop set.
	OneWay bool
	// OneWayNormalX and OneWayNormalY optionally specify the world-space blocking normal of a OneWay body. When both are 0 or non-finite, World.MoveAndSlideWith uses MoveOptions.Up (default (0, -1)).
	OneWayNormalX, OneWayNormalY float32
	// OneWayMargin optionally sets the grazing penetration margin (in pixels) for a OneWay body during World.MoveAndSlideWith. Values <= 0 or non-finite use the default margin.
	OneWayMargin float32
	// OneWayDrop lets the body fall through TileOneWay platforms, OneWay bodies and OneWay moving platforms during movement.
	OneWayDrop bool
	UserData   any

	// internalID is assigned by World when ID is 0 so Restore matches pointers by identity without falling back to slice index.
	internalID uint64
	// lastPlatformVX and lastPlatformVY remember the world-space platform velocity from the most recent grounded step for one-shot PlatformOnLeave transfer.
	lastPlatformVX float32
	lastPlatformVY float32
}

// NewBoxBody returns a Body whose Shape is a Box at (x, y) with size (w, h).
func NewBoxBody(x, y, w, h float32) *Body {
	return &Body{Shape: BoxShape(Box{X: x, Y: y, W: w, H: h})}
}

// NewCircleBody returns a Body whose Shape is a Circle centered at (x, y) with radius r.
func NewCircleBody(x, y, r float32) *Body {
	return &Body{Shape: CircleShape(Circle{X: x, Y: y, R: r})}
}

// Bounds returns the axis-aligned bounding box of b's shape.
func (b *Body) Bounds() Box { return b.Shape.Bounds() }

// Translate shifts b's shape by (dx, dy).
func (b *Body) Translate(dx, dy float32) {
	b.Shape = b.Shape.Translated(dx, dy)
}

// TileContact records one tile hit during MoveAndSlide.
// (NormalX, NormalY) points away from the tile surface into the body.
type TileContact struct {
	Col, Row         int
	Flags            TileFlags
	NormalX, NormalY float32
	// Surface holds the per-tile material and surface velocity when the TileGrid implements TileGridSurface.
	Surface TileSurface
}

// MoveResult summarizes the contacts and surface flags from one MoveAndSlide or CharacterBody.Move call.
type MoveResult struct {
	Contacts         []TileContact
	Collisions       []SlideCollision
	Grounded         bool
	OnWall           bool
	OnCeiling        bool
	OnLeftWall       bool
	OnRightWall      bool
	PlatformVelocity core.Point
}

// MoveAndSlide advances b by (VX*dt, VY*dt) and resolves axis-aligned collisions against grid, resolving X before Y. It zeroes velocity along blocked axes, updates b's Grounded, OnCeiling, OnLeftWall and OnRightWall flags, and subdivides large displacements so fast bodies do not tunnel through single-tile walls or platforms.
//
// Tiles are resolved against the bounding box of b's shape, so a Polygon or Capsule body moves as its bounds do and keeps its shape; the whole shape is translated by the resolved movement.
//
// MoveAndSlide allocates a new MoveResult.Contacts slice whenever b contacts a tile. In per-frame update loops, prefer MoveAndSlideInto with a reused *MoveResult to avoid steady-state heap allocations.
func MoveAndSlide(b *Body, grid TileGrid, dt time.Duration) MoveResult {
	var res MoveResult
	MoveAndSlideInto(b, grid, dt, &res)
	return res
}

// MoveAndSlideInto is like MoveAndSlide but writes its result into res, reusing the backing arrays of res.Contacts and res.Collisions so steady-state steps allocate nothing. When res is nil, b is moved and its contact flags are updated without recording contacts.
func MoveAndSlideInto(b *Body, grid TileGrid, dt time.Duration, res *MoveResult) {
	var contacts []TileContact
	var collisions []SlideCollision
	if res != nil {
		clear(res.Collisions)
		contacts = res.Contacts[:0]
		collisions = res.Collisions[:0]
		*res = MoveResult{
			Contacts:   contacts,
			Collisions: collisions,
		}
	}
	if b == nil {
		return
	}
	wasGrounded := b.Grounded
	b.Grounded = false
	b.OnCeiling = false
	b.OnLeftWall = false
	b.OnRightWall = false

	if b.Shape.Empty() || dt <= 0 {
		return
	}

	secs := dt.Seconds()
	totalDX := float64(b.VX) * secs
	totalDY := float64(b.VY) * secs
	if math.IsNaN(totalDX) || math.IsInf(totalDX, 0) || math.IsNaN(totalDY) || math.IsInf(totalDY, 0) {
		return
	}

	if grid == nil {
		b.Translate(float32(totalDX), float32(totalDY))
		return
	}
	gridLayer, gridMask := tileGridLayers(grid, 0, 0)
	if !layersInteract(b.Layer, b.Mask, gridLayer, gridMask) {
		b.Translate(float32(totalDX), float32(totalDY))
		return
	}
	tileW, tileH := grid.TileSize()
	cols, rows := grid.GridSize()
	if tileW <= 0 || tileH <= 0 || cols <= 0 || rows <= 0 {
		b.Translate(float32(totalDX), float32(totalDY))
		return
	}

	cellLayers, hasCellLayers := grid.(TileGridCellLayers)
	surfaceGrid, hasSurface := grid.(TileGridSurface)
	tw, th := float64(tileW), float64(tileH)
	ox, oy := tileGridOrigin(grid)
	box := b.Shape.Bounds()
	x, y := float64(box.X), float64(box.Y)
	w, h := float64(box.W), float64(box.H)

	// Subdivide any displacement exceeding half a tile to prevent tunneling through 1-tile barriers.
	steps := 1
	if sx := int(math.Ceil(math.Abs(totalDX) / (tw * 0.5))); sx > steps {
		steps = sx
	}
	if sy := int(math.Ceil(math.Abs(totalDY) / (th * 0.5))); sy > steps {
		steps = sy
	}

	stepDX := totalDX / float64(steps)
	stepDY := totalDY / float64(steps)
	record := res != nil
	var floorSurface TileSurface
	var floorCol, floorRow int
	hasFloorSurface := false

	for range steps {
		// 1. Move and resolve horizontally against TileSolid cells.
		if stepDX != 0 {
			x += stepDX
			yEps := spanEpsilon(y, h)
			minRow := max(0, int(math.Floor((y-oy+yEps)/th)))
			maxRow := min(rows-1, int(math.Ceil((y-oy+h-yEps)/th))-1)
			xEps := spanEpsilon(x, w)
			minCol := max(0, int(math.Floor((x-ox+xEps)/tw)))
			maxCol := min(cols-1, int(math.Ceil((x-ox+w-xEps)/tw))-1)

			if minRow <= maxRow && minCol <= maxCol {
				if stepDX > 0 {
					hitCol := -1
					for col := minCol; col <= maxCol; col++ {
						for row := minRow; row <= maxRow; row++ {
							if hasCellLayers {
								cl, cm := cellLayers.TileLayersAt(col, row)
								if !layersInteract(b.Layer, b.Mask, cl, cm) {
									continue
								}
							}
							if flags := grid.TileFlagsAt(col, row); flags&TileSolid != 0 {
								hitCol = col
								if record {
									var surf TileSurface
									if hasSurface {
										surf = surfaceGrid.TileSurfaceAt(col, row)
									}
									contacts = appendUniqueTileContact(contacts, TileContact{Col: col, Row: row, Flags: flags, NormalX: -1, Surface: surf})
								}
							}
						}
						if hitCol >= 0 {
							x = ox + float64(float64(hitCol)*tw) - w
							b.OnRightWall = true
							b.VX = 0
							stepDX = 0
							break
						}
					}
				} else {
					hitCol := -1
					for col := maxCol; col >= minCol; col-- {
						for row := minRow; row <= maxRow; row++ {
							if hasCellLayers {
								cl, cm := cellLayers.TileLayersAt(col, row)
								if !layersInteract(b.Layer, b.Mask, cl, cm) {
									continue
								}
							}
							if flags := grid.TileFlagsAt(col, row); flags&TileSolid != 0 {
								hitCol = col
								if record {
									var surf TileSurface
									if hasSurface {
										surf = surfaceGrid.TileSurfaceAt(col, row)
									}
									contacts = appendUniqueTileContact(contacts, TileContact{Col: col, Row: row, Flags: flags, NormalX: 1, Surface: surf})
								}
							}
						}
						if hitCol >= 0 {
							x = ox + float64(float64(hitCol+1)*tw)
							b.OnLeftWall = true
							b.VX = 0
							stepDX = 0
							break
						}
					}
				}
			}
		}

		// 2. Move and resolve vertically against TileSolid and TileOneWay cells.
		if stepDY != 0 {
			prevBottom := y + h
			y += stepDY
			xEps := spanEpsilon(x, w)
			minCol := max(0, int(math.Floor((x-ox+xEps)/tw)))
			maxCol := min(cols-1, int(math.Ceil((x-ox+w-xEps)/tw))-1)
			yEps := spanEpsilon(y, h)
			minRow := max(0, int(math.Floor((y-oy+yEps)/th)))
			maxRow := min(rows-1, int(math.Ceil((y-oy+h-yEps)/th))-1)

			if minCol <= maxCol && minRow <= maxRow {
				if stepDY > 0 {
					hitRow := -1
					for row := minRow; row <= maxRow; row++ {
						tileTop := oy + float64(float64(row)*th)
						oneWayEps := max(1e-4, float64(1e-5*math.Abs(tileTop)))
						for col := minCol; col <= maxCol; col++ {
							if hasCellLayers {
								cl, cm := cellLayers.TileLayersAt(col, row)
								if !layersInteract(b.Layer, b.Mask, cl, cm) {
									continue
								}
							}
							flags := grid.TileFlagsAt(col, row)
							solid := flags&TileSolid != 0
							oneWay := flags&TileOneWay != 0 && !b.OneWayDrop && prevBottom <= tileTop+oneWayEps
							if solid || oneWay {
								hitRow = row
								var surf TileSurface
								if hasSurface {
									surf = surfaceGrid.TileSurfaceAt(col, row)
									if tileSurfaceHasVelocity(surf) && !hasFloorSurface {
										floorSurface = surf
										floorCol, floorRow = col, row
										hasFloorSurface = true
									}
								}
								if record {
									contacts = appendUniqueTileContact(contacts, TileContact{Col: col, Row: row, Flags: flags, NormalY: -1, Surface: surf})
								}
							}
						}
						if hitRow >= 0 {
							y = oy + float64(float64(hitRow)*th) - h
							b.Grounded = true
							b.VY = 0
							stepDY = 0
							break
						}
					}
				} else {
					hitRow := -1
					for row := maxRow; row >= minRow; row-- {
						for col := minCol; col <= maxCol; col++ {
							if hasCellLayers {
								cl, cm := cellLayers.TileLayersAt(col, row)
								if !layersInteract(b.Layer, b.Mask, cl, cm) {
									continue
								}
							}
							if flags := grid.TileFlagsAt(col, row); flags&TileSolid != 0 {
								hitRow = row
								if record {
									var surf TileSurface
									if hasSurface {
										surf = surfaceGrid.TileSurfaceAt(col, row)
									}
									contacts = appendUniqueTileContact(contacts, TileContact{Col: col, Row: row, Flags: flags, NormalY: 1, Surface: surf})
								}
							}
						}
						if hitRow >= 0 {
							y = oy + float64(float64(hitRow+1)*th)
							b.OnCeiling = true
							b.VY = 0
							stepDY = 0
							break
						}
					}
				}
			}
		}

		if stepDX == 0 && stepDY == 0 {
			break
		}
	}

	// If the body was grounded with zero vertical velocity over a conveyor tile, check the supporting row directly beneath it.
	if hasSurface && !b.Grounded && wasGrounded && totalDY == 0 {
		xEps := spanEpsilon(x, w)
		minCol := max(0, int(math.Floor((x-ox+xEps)/tw)))
		maxCol := min(cols-1, int(math.Ceil((x-ox+w-xEps)/tw))-1)
		probeRow := int(math.Floor((y + h - oy + 1e-4) / th))
		if probeRow >= 0 && probeRow < rows && minCol <= maxCol {
			tileTop := oy + float64(float64(probeRow)*th)
			if math.Abs((y+h)-tileTop) <= max(1e-3, 1e-4*th) {
				for col := minCol; col <= maxCol; col++ {
					if hasCellLayers {
						cl, cm := cellLayers.TileLayersAt(col, probeRow)
						if !layersInteract(b.Layer, b.Mask, cl, cm) {
							continue
						}
					}
					flags := grid.TileFlagsAt(col, probeRow)
					if flags&TileSolid != 0 || (flags&TileOneWay != 0 && !b.OneWayDrop) {
						surf := surfaceGrid.TileSurfaceAt(col, probeRow)
						if tileSurfaceHasVelocity(surf) {
							floorSurface = surf
							floorCol, floorRow = col, probeRow
							hasFloorSurface = true
							b.Grounded = true
							if record {
								contacts = appendUniqueTileContact(contacts, TileContact{Col: col, Row: probeRow, Flags: flags, NormalY: -1, Surface: surf})
							}
							break
						}
					}
				}
			}
		}
	}

	// Carry a grounded body horizontally by the floor tile's surface velocity, stopping against solid walls.
	if hasFloorSurface {
		cx := ox + float64((float64(floorCol)+0.5)*tw)
		cy := oy + float64((float64(floorRow)+0.5)*th)
		svx, _ := tileSurfaceVelocityAt(floorSurface, x+float64(w*0.5), y+h, cx, cy)
		carryDX := svx * secs
		if carryDX != 0 && !math.IsNaN(carryDX) && !math.IsInf(carryDX, 0) {
			cSteps := max(1, int(math.Ceil(math.Abs(carryDX)/(tw*0.5))))
			cStepDX := carryDX / float64(cSteps)
			for range cSteps {
				x += cStepDX
				yEps := spanEpsilon(y, h)
				minRow := max(0, int(math.Floor((y-oy+yEps)/th)))
				maxRow := min(rows-1, int(math.Ceil((y-oy+h-yEps)/th))-1)
				xEps := spanEpsilon(x, w)
				minCol := max(0, int(math.Floor((x-ox+xEps)/tw)))
				maxCol := min(cols-1, int(math.Ceil((x-ox+w-xEps)/tw))-1)
				if minRow <= maxRow && minCol <= maxCol {
					if cStepDX > 0 {
						hitCol := -1
						for col := minCol; col <= maxCol; col++ {
							for row := minRow; row <= maxRow; row++ {
								if hasCellLayers {
									cl, cm := cellLayers.TileLayersAt(col, row)
									if !layersInteract(b.Layer, b.Mask, cl, cm) {
										continue
									}
								}
								if flags := grid.TileFlagsAt(col, row); flags&TileSolid != 0 {
									hitCol = col
								}
							}
							if hitCol >= 0 {
								x = ox + float64(float64(hitCol)*tw) - w
								b.OnRightWall = true
								break
							}
						}
						if hitCol >= 0 {
							break
						}
					} else {
						hitCol := -1
						for col := maxCol; col >= minCol; col-- {
							for row := minRow; row <= maxRow; row++ {
								if hasCellLayers {
									cl, cm := cellLayers.TileLayersAt(col, row)
									if !layersInteract(b.Layer, b.Mask, cl, cm) {
										continue
									}
								}
								if flags := grid.TileFlagsAt(col, row); flags&TileSolid != 0 {
									hitCol = col
								}
							}
							if hitCol >= 0 {
								x = ox + float64(float64(hitCol+1)*tw)
								b.OnLeftWall = true
								break
							}
						}
						if hitCol >= 0 {
							break
						}
					}
				}
			}
		}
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

	if res != nil {
		res.Contacts = contacts
		res.Collisions = collisions
		res.Grounded = b.Grounded
		res.OnWall = b.OnLeftWall || b.OnRightWall
		res.OnCeiling = b.OnCeiling
		res.OnLeftWall = b.OnLeftWall
		res.OnRightWall = b.OnRightWall
	}
}

func appendUniqueTileContact(contacts []TileContact, c TileContact) []TileContact {
	for _, existing := range contacts {
		if existing.Col == c.Col && existing.Row == c.Row &&
			existing.NormalX == c.NormalX && existing.NormalY == c.NormalY {
			return contacts
		}
	}
	return append(contacts, c)
}

// spanEpsilon returns a small inward tolerance so a body resting flush on a tile seam does not snag on adjacent tiles due to float32 rounding.
func spanEpsilon(origin, size float64) float64 {
	return min(size*0.25, max(1e-4, 1e-5*(math.Abs(origin)+math.Abs(size))))
}
