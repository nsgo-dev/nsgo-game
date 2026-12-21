package physics

import (
	"cmp"
	"slices"

	"github.com/nsgo-dev/nsgo/core"
)

// RigidWorld queries. They see each body at its current pose, a box turned by its Angle included, and all but QueryPoint see its Tiles and TileLayers, sharing the hit types and QueryMask of World's queries: QueryBodies selects bodies that are not sensors, QuerySensors sensors, and QueryTiles and QueryOneWay the tiles. A zero QueryMask means QueryAll and a zero LayerMask means LayerAll; bodies match when their effective Layer shares a bit with LayerMask, and tile grids match via TileLayer, TileGridLayers, and per-cell TileGridCellLayers (defaulting to LayerAll when unset).

// WorldShape returns b's shape at its current pose in world coordinates: a Box or Circle where (X, Y) puts it, a Box turned by a non-zero Angle as a Polygon, and a Polygon, Capsule, Segment or Chain as Step last placed it, or where its current pose puts it if it was moved since.
func (b *RigidBody) WorldShape() Shape {
	if b == nil {
		return Shape{}
	}
	switch b.Shape.Kind {
	case ShapeBox:
		w, h := b.Shape.Box.W, b.Shape.Box.H
		if b.Angle == 0 {
			return BoxShape(Box{X: b.X - float32(w*0.5), Y: b.Y - float32(h*0.5), W: w, H: h})
		}
		return PolygonShape(NewBoxPolygon(b.X, b.Y, w, h, b.Angle))
	case ShapeCircle:
		return CircleShape(Circle{X: b.X, Y: b.Y, R: b.Shape.Circle.R})
	}
	if b.hasLocal && b.Shape == b.synced {
		s, _ := b.poseShape()
		return s
	}
	return b.Shape
}

// queryMatches reports whether a query with mask and layerMask (already defaulted) sees b.
func queryMatches(b *RigidBody, mask QueryMask, layerMask LayerMask) bool {
	if b == nil || b.Shape.Empty() {
		return false
	}
	if b.Shape.Kind == ShapeCompound {
		children, _, _, _, ok := b.rigidCompoundChildren()
		if !ok {
			return false
		}
		for i := range children {
			if childMatchesQuery(b, children[i], mask, layerMask) {
				return true
			}
		}
		return false
	}
	if effectiveLayer(b.Layer)&layerMask == 0 {
		return false
	}
	if b.Sensor {
		return mask&QuerySensors != 0
	}
	return mask&QueryBodies != 0
}

func childMatchesQuery(b *RigidBody, c CompoundChild, mask QueryMask, layerMask LayerMask) bool {
	if c.Shape.Empty() {
		return false
	}
	if childEffectiveLayer(c.Layer, b.Layer)&layerMask == 0 {
		return false
	}
	if b.Sensor || c.Sensor {
		return mask&QuerySensors != 0
	}
	return mask&QueryBodies != 0
}

// QueryPoint returns the bodies of w matching mask and layerMask whose shape contains (x, y), in RigidWorld.Bodies order. Tiles are not bodies, so QueryTiles and QueryOneWay select nothing here; read a tile with TileFlagsAt.
func (w *RigidWorld) QueryPoint(x, y float32, mask QueryMask, layerMask LayerMask) []*RigidBody {
	return w.QueryPointWith(x, y, QueryOptions{QueryMask: mask, LayerMask: layerMask})
}

// QueryPointWith returns the bodies of w matching opts whose shape contains (x, y), in RigidWorld.Bodies order.
func (w *RigidWorld) QueryPointWith(x, y float32, opts QueryOptions) []*RigidBody {
	if w == nil || !isFinite32(x) || !isFinite32(y) {
		return nil
	}
	mask := opts.QueryMask
	if mask == 0 {
		mask = QueryAll
	}
	if mask&(QueryBodies|QuerySensors) == 0 {
		return nil
	}
	layerMask := effectiveLayer(opts.LayerMask)
	var hits []*RigidBody
	for _, b := range w.Bodies {
		if rigidBodyExcludedWith(b, opts.IgnoreRigidBody, opts.ExcludeRigidBodies) || b.Shape.Empty() {
			continue
		}
		if b.Shape.Kind == ShapeCompound {
			children, px, py, ang, ok := b.rigidCompoundChildren()
			if !ok {
				continue
			}
			for i := range children {
				c := children[i]
				if childMatchesQuery(b, c, mask, layerMask) && c.WorldShape(float32(px), float32(py), float32(ang)).Contains(x, y) {
					hits = append(hits, b)
					break
				}
			}
			continue
		}
		if queryMatches(b, mask, layerMask) && b.WorldShape().Contains(x, y) {
			hits = append(hits, b)
		}
	}
	return hits
}

// QueryOverlap returns the bodies and tiles of w matching mask and layerMask that overlap shape, in deterministic order: bodies in RigidWorld.Bodies order, then tiles from Tiles and TileLayers in row-major order. Each hit's Contact normal points from the hit toward shape.
func (w *RigidWorld) QueryOverlap(shape Shape, mask QueryMask, layerMask LayerMask) []OverlapHit {
	return w.QueryOverlapWith(shape, QueryOptions{QueryMask: mask, LayerMask: layerMask})
}

// QueryOverlapWith returns the bodies and tiles of w matching opts that overlap shape, in deterministic order: bodies in RigidWorld.Bodies order, then tiles from Tiles and TileLayers in row-major order. Each hit's Contact normal points from the hit toward shape.
func (w *RigidWorld) QueryOverlapWith(shape Shape, opts QueryOptions) []OverlapHit {
	if w == nil || shape.Empty() {
		return nil
	}
	mask := opts.QueryMask
	if mask == 0 {
		mask = QueryAll
	}
	layerMask := effectiveLayer(opts.LayerMask)
	var hits []OverlapHit
	for _, b := range w.Bodies {
		if rigidBodyExcludedWith(b, opts.IgnoreRigidBody, opts.ExcludeRigidBodies) || b.Shape.Empty() {
			continue
		}
		if b.Shape.Kind == ShapeCompound {
			children, px, py, ang, ok := b.rigidCompoundChildren()
			if !ok {
				continue
			}
			var best Contact
			for i := range children {
				c := children[i]
				if !childMatchesQuery(b, c, mask, layerMask) {
					continue
				}
				if ct := TestShapes(shape, c.WorldShape(float32(px), float32(py), float32(ang))); ct.Hit && (!best.Hit || ct.Depth > best.Depth) {
					best = ct
				}
			}
			if best.Hit {
				hits = append(hits, OverlapHit{RigidBody: b, Contact: best})
			}
			continue
		}
		if !queryMatches(b, mask, layerMask) {
			continue
		}
		if c := TestShapes(shape, b.WorldShape()); c.Hit {
			hits = append(hits, OverlapHit{RigidBody: b, Contact: c})
		}
	}
	if tileGridMatchesLayer(w.Tiles, w.TileLayer, layerMask) {
		hits = appendTileOverlapsFiltered(hits, w.Tiles, layerMask, shape, mask)
	}
	for _, g := range w.TileLayers {
		if !tileGridMatchesLayer(g, 0, layerMask) {
			continue
		}
		hits = appendTileOverlapsFiltered(hits, g, layerMask, shape, mask)
	}
	return hits
}

func raycastRigidBodyFilteredOpt(fx, fy, dx, dy float64, b *RigidBody, mask QueryMask, layerMask LayerMask, hitFromInside bool) (RaycastHit, bool) {
	if b == nil || b.Shape.Empty() {
		return RaycastHit{}, false
	}
	if b.Shape.Kind == ShapeCompound {
		children, px, py, ang, ok := b.rigidCompoundChildren()
		if !ok {
			return RaycastHit{}, false
		}
		var best RaycastHit
		found := false
		for i := range children {
			c := children[i]
			if !childMatchesQuery(b, c, mask, layerMask) {
				continue
			}
			if h, ok := raycastShapeOpt(fx, fy, dx, dy, c.WorldShape(float32(px), float32(py), float32(ang)), hitFromInside); ok && (!found || h.T < best.T) {
				best, found = h, true
			}
		}
		return best, found
	}
	if !queryMatches(b, mask, layerMask) {
		return RaycastHit{}, false
	}
	return raycastShapeOpt(fx, fy, dx, dy, b.WorldShape(), hitFromInside)
}

// Raycast casts the segment from from to to against the bodies and tiles of w matching mask and layerMask and returns every hit sorted by ascending T in [0, 1]. Equal distances keep bodies, in RigidWorld.Bodies order, before tiles, in the order the ray crosses them. A segment with an end that is not finite hits nothing.
func (w *RigidWorld) Raycast(from, to core.Point, mask QueryMask, layerMask LayerMask) []RaycastHit {
	return w.RaycastWith(from, to, RaycastOptions{
		QueryMask:     mask,
		LayerMask:     layerMask,
		HitFromInside: true,
	})
}

// RaycastWith casts the segment from from to to against the bodies and tiles of w (including TileLayers) matching opts and returns every hit sorted by ascending T in [0, 1]. A zero opts.QueryMask defaults to QueryAll, a zero opts.LayerMask defaults to LayerAll, and opts.HitFromInside defaults to false.
func (w *RigidWorld) RaycastWith(from, to core.Point, opts RaycastOptions) []RaycastHit {
	if w == nil || !segmentFinite(from, to) {
		return nil
	}
	mask := opts.QueryMask
	if mask == 0 {
		mask = QueryAll
	}
	layerMask := effectiveLayer(opts.LayerMask)
	fx, fy := float64(from.X), float64(from.Y)
	dx, dy := float64(to.X)-fx, float64(to.Y)-fy
	var hits []RaycastHit
	for _, b := range w.Bodies {
		if rigidBodyExcludedWith(b, opts.IgnoreRigidBody, opts.ExcludeRigidBodies) {
			continue
		}
		if h, ok := raycastRigidBodyFilteredOpt(fx, fy, dx, dy, b, mask, layerMask, opts.HitFromInside); ok {
			h.RigidBody = b
			hits = append(hits, h)
		}
	}
	if mask&(QueryTiles|QueryOneWay) != 0 {
		if tileGridMatchesLayer(w.Tiles, w.TileLayer, layerMask) {
			hits = append(hits, raycastTilesOpt(fx, fy, dx, dy, w.Tiles, layerMask, mask, 1, false, opts.HitFromInside)...)
		}
		for _, g := range w.TileLayers {
			if !tileGridMatchesLayer(g, 0, layerMask) {
				continue
			}
			hits = append(hits, raycastTilesOpt(fx, fy, dx, dy, g, layerMask, mask, 1, false, opts.HitFromInside)...)
		}
	}
	slices.SortStableFunc(hits, func(a, b RaycastHit) int {
		return cmp.Compare(a.T, b.T)
	})
	return hits
}

// RaycastFirst returns the nearest hit along the segment from from to to among the bodies and tiles of w matching mask and layerMask, with its point and surface normal. Of hits at the same distance, the body first in RigidWorld.Bodies wins, and a body wins over a tile. A segment with an end that is not finite hits nothing.
func (w *RigidWorld) RaycastFirst(from, to core.Point, mask QueryMask, layerMask LayerMask) (RaycastHit, bool) {
	return w.RaycastFirstWith(from, to, RaycastOptions{
		QueryMask:     mask,
		LayerMask:     layerMask,
		HitFromInside: true,
	})
}

// RaycastFirstWith returns the nearest hit along the segment from from to to among the bodies and tiles of w (including TileLayers) matching opts. A zero opts.QueryMask defaults to QueryAll, a zero opts.LayerMask defaults to LayerAll, and opts.HitFromInside defaults to false.
func (w *RigidWorld) RaycastFirstWith(from, to core.Point, opts RaycastOptions) (RaycastHit, bool) {
	if w == nil || !segmentFinite(from, to) {
		return RaycastHit{}, false
	}
	mask := opts.QueryMask
	if mask == 0 {
		mask = QueryAll
	}
	layerMask := effectiveLayer(opts.LayerMask)
	fx, fy := float64(from.X), float64(from.Y)
	dx, dy := float64(to.X)-fx, float64(to.Y)-fy
	var best RaycastHit
	found := false
	maxT := 1.0
	for _, b := range w.Bodies {
		if rigidBodyExcludedWith(b, opts.IgnoreRigidBody, opts.ExcludeRigidBodies) {
			continue
		}
		if h, ok := raycastRigidBodyFilteredOpt(fx, fy, dx, dy, b, mask, layerMask, opts.HitFromInside); ok && (!found || h.T < best.T) {
			h.RigidBody = b
			best, found = h, true
			maxT = float64(h.T)
		}
	}
	if mask&(QueryTiles|QueryOneWay) != 0 {
		checkGrid := func(g TileGrid) {
			if tiles := raycastTilesOpt(fx, fy, dx, dy, g, layerMask, mask, maxT, true, opts.HitFromInside); len(tiles) > 0 && (!found || tiles[0].T < best.T) {
				best, found = tiles[0], true
				maxT = float64(tiles[0].T)
			}
		}
		if tileGridMatchesLayer(w.Tiles, w.TileLayer, layerMask) {
			checkGrid(w.Tiles)
		}
		for _, g := range w.TileLayers {
			if !tileGridMatchesLayer(g, 0, layerMask) {
				continue
			}
			checkGrid(g)
		}
	}
	return best, found
}

// segmentFinite reports whether both ends of the segment from from to to are finite.
func segmentFinite(from, to core.Point) bool {
	return isFinite32(float32(from.X)) && isFinite32(float32(from.Y)) && isFinite32(float32(to.X)) && isFinite32(float32(to.Y))
}
