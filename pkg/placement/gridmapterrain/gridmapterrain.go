// Package gridmapterrain is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package gridmapterrain puts placement grids on 3D grid maps: a [Terrain] that tells a placement.Grid which cells of one floor of a world3d.GridMap exist and which tags each carries, from the names of their mesh tiles, and converts between placement cells, grid map coordinates and world space, so a view snaps a pointer's ray to a cell and draws a ghost on the floor.
//
// A placement cell (x, y) is the grid map cell (x, Floor, y): placement's columns are the map's X and its rows the map's Z, so seen from above, with +X to the right and +Z toward the viewer, a footprint turns clockwise as it does on a 2D map.
package gridmapterrain

import (
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/placement"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// Terrain is a placement.Terrain and placement.LatticeTerrain over one floor of a 3D grid map: a cell is on the map when the floor has a mesh tile there, and its tags are the ones Tags gives the tile's name. Objects stand on top of the floor, in the layer of cells above it. A game that adds tags of its own embeds a Terrain and overrides HasTag. Terrain reads the map on every call, so edits to the map count at once.
type Terrain struct {
	// Map is the grid map.
	Map *world3d.GridMap
	// Floor is the Y coordinate of the map's cells that make up the ground.
	Floor int
	// Tags gives each mesh tile, by its name in the map's library, the tags of the cells it fills, such as {"grass": {"soil"}, "path": {"road"}}.
	Tags map[string][]string
}

// Lattice returns placement.Square.
func (t *Terrain) Lattice() placement.Lattice { return placement.Square }

// Coord returns the grid map coordinates of c's floor cell.
func (t *Terrain) Coord(c placement.Cell) world3d.GridCoord {
	return world3d.GridCoord{X: c.X, Y: t.Floor, Z: c.Y}
}

// Contains reports whether the floor has a mesh tile at c.
func (t *Terrain) Contains(c placement.Cell) bool {
	cell, ok := t.Map.Cell(t.Coord(c))
	return ok && cell.TileID != 0
}

// HasTag reports whether Tags gives tag to the floor's mesh tile at c.
func (t *Terrain) HasTag(c placement.Cell, tag string) bool {
	cell, ok := t.Map.Cell(t.Coord(c))
	if !ok || t.Map.Library == nil {
		return false
	}
	def, ok := t.Map.Library.Get(cell.TileID)
	return ok && slices.Contains(t.Tags[def.Name], tag)
}

// Surface returns the world-space height of the top of the floor, which objects stand on.
func (t *Terrain) Surface() float32 {
	return t.Map.Origin.Y + float32(t.Floor+1)*t.Map.CellSize.Y
}

// CellAt returns the cell whose column of the map holds p, a point in world space; its height does not matter.
func (t *Terrain) CellAt(p math3d.Vec3) placement.Cell {
	m := t.Map
	return placement.Cell{
		X: int(math.Floor(float64((p.X - m.Origin.X) / m.CellSize.X))),
		Y: int(math.Floor(float64((p.Z - m.Origin.Z) / m.CellSize.Z))),
	}
}

// CellOnRay returns the cell where ray, such as the one through a pointer from the camera, meets the top of the floor, and false when the ray runs parallel to it or points away from it.
func (t *Terrain) CellOnRay(ray math3d.Ray) (placement.Cell, bool) {
	surface := math3d.PlaneFromPointNormal(math3d.Vec3{Y: t.Surface()}, math3d.Vec3{Y: 1})
	d, ok := ray.IntersectPlane(surface)
	if !ok {
		return placement.Cell{}, false
	}
	return t.CellAt(ray.At(d)), true
}

// Center returns the world-space center of the top of c's floor cell, where a view draws a ghost's cell or stands an object's mesh.
func (t *Terrain) Center(c placement.Cell) math3d.Vec3 {
	m := t.Map
	return math3d.Vec3{
		X: m.Origin.X + (float32(c.X)+0.5)*m.CellSize.X,
		Y: t.Surface(),
		Z: m.Origin.Z + (float32(c.Y)+0.5)*m.CellSize.Z,
	}
}

// Orientation returns the grid map orientation, a turn about +Y, that turns a mesh as placement turns a footprint by rotation quarter turns: clockwise seen from above. A mesh placed in the cell above the floor with world3d.GridMap.SetCell and this orientation faces the way the object's footprint does.
func Orientation(rotation int) uint8 {
	// Orientations 0 to 3 turn counterclockwise about +Y seen from above, and placement turns clockwise.
	return uint8((4 - ((rotation%4)+4)%4) % 4)
}
