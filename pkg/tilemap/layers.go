package tilemap

import (
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo/core"
)

// TileMaterial holds resolved physics surface material properties for a physics layer or tile.
type TileMaterial struct {
	// Friction is the Coulomb friction coefficient when HasFriction is true.
	Friction    float32
	HasFriction bool
	// Restitution is the bounce coefficient in [0, 1] when HasRestitution is true.
	Restitution    float32
	HasRestitution bool
}

// Effective merges override onto m, replacing friction and restitution only where override sets them.
func (m TileMaterial) Effective(override TileMaterial) TileMaterial {
	out := m
	if override.HasFriction {
		out.Friction = override.Friction
		out.HasFriction = true
	}
	if override.HasRestitution {
		out.Restitution = override.Restitution
		out.HasRestitution = true
	}
	return out
}

// TilesetPhysicsLayer declares one named physics collision layer on a Tileset.
type TilesetPhysicsLayer struct {
	// Name uniquely identifies the physics layer on this tileset.
	Name string
	// LayerNames are the authored collision layer names (matching game.yaml physics.layers).
	LayerNames []string
	// MaskNames are the authored collision mask names (matching game.yaml physics.layers).
	MaskNames []string
	// Layer is the resolved 2D collision layer bitmask (0 defaults to physics.LayerAll).
	Layer physics.LayerMask
	// Mask is the resolved 2D collision filter mask (0 defaults to physics.LayerAll).
	Mask physics.LayerMask
	// MaterialPath is the optional physics material file path authored on this layer (such as "materials/stone.physics.yaml").
	MaterialPath string
	// Material holds the resolved material properties for this layer.
	Material TileMaterial
}

// TilePhysics holds one tile's collision shapes, one-way mode, constant surface velocity and material override on one physics layer.
type TilePhysics struct {
	// Shapes are the tile's collision shapes on this physics layer in tile coordinates. When empty, the tile fills its cell on this layer.
	Shapes []TileShape
	// OneWay makes this tile's shapes on this physics layer block only from above.
	OneWay bool
	// VelocityX and VelocityY set the constant linear surface velocity in world units per second (for example a conveyor belt).
	VelocityX float32
	VelocityY float32
	// AngularVelocity sets the constant angular surface velocity in radians per second about the tile center.
	AngularVelocity float32
	// MaterialPath is the optional physics material file path overriding the layer's MaterialPath.
	MaterialPath string
	// Material holds resolved per-tile material overrides (fields with HasFriction / HasRestitution override the layer's Material).
	Material TileMaterial
}

// Flipped returns tp mirrored and rotated according to the Tiled flip bits in flags for a tile of tileWidth by tileHeight.
// Shapes, linear surface velocity (VelocityX, VelocityY) and angular surface velocity (AngularVelocity) all follow the flip transform.
func (tp TilePhysics) Flipped(flags uint32, tileWidth, tileHeight float32) TilePhysics {
	flags &= FlipMask
	if flags == 0 {
		return tp
	}
	if len(tp.Shapes) > 0 {
		shapes := make([]TileShape, len(tp.Shapes))
		for i, s := range tp.Shapes {
			shapes[i] = s.Flipped(flags, tileWidth, tileHeight)
		}
		tp.Shapes = shapes
	}
	if tp.VelocityX != 0 || tp.VelocityY != 0 || tp.AngularVelocity != 0 {
		a, b, c, d, _, _ := flipMatrix(flags, 0, 0, tileWidth, tileHeight)
		vx, vy := tp.VelocityX, tp.VelocityY
		tp.VelocityX = a*vx + c*vy
		tp.VelocityY = b*vx + d*vy
		// Mirror flips (determinant < 0) reverse rotation direction.
		if a*d-b*c < 0 {
			tp.AngularVelocity = -tp.AngularVelocity
		}
	}
	return tp
}

// TilesetNavigationLayer declares one named navigation layer on a Tileset.
type TilesetNavigationLayer struct {
	// Name uniquely identifies the navigation layer on this tileset.
	Name string
	// Flags holds optional navigation layer bitmask (matching pathfind.NavFlags; 0 defaults to walk).
	Flags uint32
}

// TileNavigation holds one tile's walkable navigation polygons, area ID and optional flags on one navigation layer.
type TileNavigation struct {
	// Polygon are the vertices of the walkable polygon in the tile's coordinates, the first when the tile has several.
	Polygon []core.Point
	// Extra are the tile's further walkable polygons, separate from Polygon, in the tile's coordinates (TileNavigationDoc.Polygons beyond the first).
	Extra [][]core.Point
	// Area is the navigation area ID (0 for default, matching pathfind.NavArea).
	Area uint8
	// Flags holds optional per-tile navigation flags overriding the navigation layer's Flags when non-zero.
	Flags uint32
}

// Polygons returns every walkable polygon of tn: Polygon, when it has points, followed by Extra.
func (tn TileNavigation) Polygons() [][]core.Point {
	out := make([][]core.Point, 0, 1+len(tn.Extra))
	if len(tn.Polygon) > 0 {
		out = append(out, tn.Polygon)
	}
	return append(out, tn.Extra...)
}

// Flipped returns tn with its Polygon and Extra polygons mirrored and rotated according to the Tiled flip bits in flags for a tile of tileWidth by tileHeight.
func (tn TileNavigation) Flipped(flags uint32, tileWidth, tileHeight float32) TileNavigation {
	flags &= FlipMask
	if flags == 0 || (len(tn.Polygon) == 0 && len(tn.Extra) == 0) {
		return tn
	}
	a, b, c, d, e, f := flipMatrix(flags, 0, 0, tileWidth, tileHeight)
	flip := func(poly []core.Point) []core.Point {
		if poly == nil {
			return nil
		}
		pts := make([]core.Point, len(poly))
		for i, p := range poly {
			x, y := float32(p.X), float32(p.Y)
			pts[i] = core.Point{X: core.Points(a*x + c*y + e), Y: core.Points(b*x + d*y + f)}
		}
		return pts
	}
	tn.Polygon = flip(tn.Polygon)
	if tn.Extra != nil {
		extra := make([][]core.Point, len(tn.Extra))
		for i, poly := range tn.Extra {
			extra[i] = flip(poly)
		}
		tn.Extra = extra
	}
	return tn
}

// PhysicsLayers returns the unique physics layers declared across m's tilesets, in declaration order (first declaration wins for a repeated name).
func (m *Tilemap) PhysicsLayers() []TilesetPhysicsLayer {
	if m == nil {
		return nil
	}
	var out []TilesetPhysicsLayer
	var seen map[string]bool
	for _, ts := range m.Tilesets {
		if ts == nil || len(ts.PhysicsLayers) == 0 {
			continue
		}
		for _, pl := range ts.PhysicsLayers {
			if pl.Name == "" {
				continue
			}
			if seen == nil {
				seen = make(map[string]bool)
			}
			if seen[pl.Name] {
				continue
			}
			seen[pl.Name] = true
			cp := pl
			if pl.LayerNames != nil {
				cp.LayerNames = slices.Clone(pl.LayerNames)
			}
			if pl.MaskNames != nil {
				cp.MaskNames = slices.Clone(pl.MaskNames)
			}
			out = append(out, cp)
		}
	}
	return out
}

// PhysicsLayer returns the first declared TilesetPhysicsLayer named name across m's tilesets, and whether one exists.
func (m *Tilemap) PhysicsLayer(name string) (TilesetPhysicsLayer, bool) {
	if m == nil || name == "" {
		return TilesetPhysicsLayer{}, false
	}
	for _, ts := range m.Tilesets {
		if ts == nil {
			continue
		}
		for _, pl := range ts.PhysicsLayers {
			if pl.Name == name {
				return pl, true
			}
		}
	}
	return TilesetPhysicsLayer{}, false
}

// TilePhysics returns the TilePhysics definition of gid's tile on physics layer layerName, flipped and rotated by gid's flip bits, and whether the tile defines one on that layer.
func (m *Tilemap) TilePhysics(gid uint32, layerName string) (TilePhysics, bool) {
	return m.TileCellPhysics(TileCell{GID: gid}, layerName)
}

// TileCellPhysics returns the TilePhysics definition of cell on physics layer layerName, applying any
// TileAlternative.Shapes override and flipping shapes and surface velocities by the composed flip flags
// of the alternative and cell, and whether the tile defines physics on that layer.
func (m *Tilemap) TileCellPhysics(cell TileCell, layerName string) (TilePhysics, bool) {
	if m == nil || layerName == "" || cell.GID&TileIDMask == 0 {
		return TilePhysics{}, false
	}
	ts, localID := m.TilesetForGID(cell.GID)
	if ts == nil || len(ts.TilePhysics) == 0 {
		return TilePhysics{}, false
	}
	byLayer, ok := ts.TilePhysics[localID]
	if !ok {
		return TilePhysics{}, false
	}
	tp, ok := byLayer[layerName]
	if !ok {
		return TilePhysics{}, false
	}
	var altFlags uint32
	if cell.Alt > 0 {
		if alt, aok := tileAlternativeFor(ts, localID, cell.Alt); aok {
			altFlags = alt.FlipFlags
			if len(alt.Shapes) > 0 {
				tp.Shapes = alt.Shapes
			}
		}
	}
	flags := composeFlipFlags(altFlags, cell.GID&FlipMask)
	if flags == 0 {
		return tp, true
	}
	tw, th := m.tileBox(ts, localID)
	return tp.Flipped(flags, tw, th), true
}

// NavigationLayers returns the unique navigation layers declared across m's tilesets, in declaration order.
func (m *Tilemap) NavigationLayers() []TilesetNavigationLayer {
	if m == nil {
		return nil
	}
	var out []TilesetNavigationLayer
	var seen map[string]bool
	for _, ts := range m.Tilesets {
		if ts == nil || len(ts.NavigationLayers) == 0 {
			continue
		}
		for _, nl := range ts.NavigationLayers {
			if nl.Name == "" {
				continue
			}
			if seen == nil {
				seen = make(map[string]bool)
			}
			if seen[nl.Name] {
				continue
			}
			seen[nl.Name] = true
			out = append(out, nl)
		}
	}
	return out
}

// NavigationLayer returns the first declared TilesetNavigationLayer named name across m's tilesets, and whether one exists.
func (m *Tilemap) NavigationLayer(name string) (TilesetNavigationLayer, bool) {
	if m == nil || name == "" {
		return TilesetNavigationLayer{}, false
	}
	for _, ts := range m.Tilesets {
		if ts == nil {
			continue
		}
		for _, nl := range ts.NavigationLayers {
			if nl.Name == name {
				return nl, true
			}
		}
	}
	return TilesetNavigationLayer{}, false
}

// TileNavigation returns the TileNavigation definition of gid's tile on navigation layer layerName, flipped and rotated by gid's flip bits, and whether the tile defines one on that layer.
func (m *Tilemap) TileNavigation(gid uint32, layerName string) (TileNavigation, bool) {
	return m.TileCellNavigation(TileCell{GID: gid}, layerName)
}

// TileCellNavigation returns the TileNavigation definition of cell on navigation layer layerName,
// flipping its polygon by the composed flip flags of its TileAlternative and cell, and whether the
// tile defines navigation on that layer.
func (m *Tilemap) TileCellNavigation(cell TileCell, layerName string) (TileNavigation, bool) {
	if m == nil || layerName == "" || cell.GID&TileIDMask == 0 {
		return TileNavigation{}, false
	}
	ts, localID := m.TilesetForGID(cell.GID)
	if ts == nil || len(ts.TileNavigation) == 0 {
		return TileNavigation{}, false
	}
	byLayer, ok := ts.TileNavigation[localID]
	if !ok {
		return TileNavigation{}, false
	}
	tn, ok := byLayer[layerName]
	if !ok {
		return TileNavigation{}, false
	}
	var altFlags uint32
	if cell.Alt > 0 {
		if alt, aok := tileAlternativeFor(ts, localID, cell.Alt); aok {
			altFlags = alt.FlipFlags
		}
	}
	flags := composeFlipFlags(altFlags, cell.GID&FlipMask)
	if flags == 0 {
		return tn, true
	}
	tw, th := m.tileBox(ts, localID)
	return tn.Flipped(flags, tw, th), true
}
