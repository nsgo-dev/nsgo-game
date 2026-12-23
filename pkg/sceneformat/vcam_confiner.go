package sceneformat

import (
	"fmt"
	"maps"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/camera"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo/core"
)

func vcamConfinerError(vcamID, msg string) error {
	return &ComponentError{
		Object:    vcamID,
		Component: VCamComponentName,
		Field:     "confiner",
		Msg:       msg,
	}
}

func (s *VCamSystem) confinerObject(vcamID, confinerID string) (*ObjectDoc, error) {
	co := s.docObjects[confinerID]
	if co == nil {
		return nil, vcamConfinerError(vcamID, fmt.Sprintf("confiner object %q not found", confinerID))
	}
	return co, nil
}

// resolveWorldTransform2D returns the live world transform of the 2D object id when it was built, else the one its document hierarchy gives.
func (s *VCamSystem) resolveWorldTransform2D(id string) math2d.Affine {
	if s.built2D != nil {
		if bo := s.built2D.Objects[id]; bo != nil && !bo.freed {
			return bo.World
		}
	}
	world := math2d.Identity()
	for cur := s.docObjects[id]; cur != nil; cur = s.docParents[cur.ID] {
		world = cur.LocalTransform().Mul(world)
	}
	return world
}

// buildConfiner2D builds the Confiner2D of a 2D vcam from its confiner object, or returns nil when spec.Confiner is empty.
//
// The area is the object's polygon2d outline (its convex hull), else its collider2d or trigger2d box, else the unit square its transform scales (a scaleX by scaleY box centered on its origin), all placed by the object's world transform. An area that stays an axis-aligned rectangle becomes Confiner2D.Bounds, intersected with the scene camera bounds; any other becomes Confiner2D.Polygon, cut to the scene camera bounds and with them as Bounds.
func (s *VCamSystem) buildConfiner2D(o *ObjectDoc, spec VCamSpec, sceneBounds2D *core.Bounds) (*camera.Confiner2D, error) {
	if spec.Confiner == "" {
		return nil, nil
	}
	co, err := s.confinerObject(o.ID, spec.Confiner)
	if err != nil {
		return nil, err
	}
	local, err := confinerOutline2D(o.ID, co)
	if err != nil {
		return nil, err
	}
	world := s.resolveWorldTransform2D(co.ID)
	pts := make([]core.Point, len(local))
	for i, p := range local {
		w := world.TransformPoint(p)
		pts[i] = core.Point{X: core.Points(w.X), Y: core.Points(w.Y)}
	}

	var conf *camera.Confiner2D
	if rect, ok := axisAlignedRect(pts); ok {
		if sceneBounds2D != nil {
			rect, ok = intersectBounds(rect, *sceneBounds2D)
			if !ok {
				return nil, vcamConfinerError(o.ID, fmt.Sprintf("confiner object %q lies outside the scene camera bounds", co.ID))
			}
		}
		conf = &camera.Confiner2D{Bounds: &rect}
	} else {
		conf, err = camera.NewPolygonConfiner2D(pts)
		if err != nil {
			return nil, vcamConfinerError(o.ID, fmt.Sprintf("confiner object %q outline does not span an area: %v", co.ID, err))
		}
		if sceneBounds2D != nil {
			// The Director clamps every pose to the scene bounds after the confiner, so the polygon is cut to them first; otherwise that clamp could push a view the polygon placed past the bounds back across a slanted wall.
			clipped, err := camera.NewPolygonConfiner2D(clipPolygonToBounds(conf.Polygon, *sceneBounds2D))
			if err != nil {
				return nil, vcamConfinerError(o.ID, fmt.Sprintf("confiner object %q lies outside the scene camera bounds", co.ID))
			}
			conf = clipped
			b := *sceneBounds2D
			conf.Bounds = &b
		}
	}
	conf.Smoothing = spec.ConfinerSmoothing
	return conf, nil
}

// confinerOutline2D returns the local-space outline of a 2D confiner object.
func confinerOutline2D(vcamID string, co *ObjectDoc) ([]math2d.Vec2, error) {
	if raw, ok := co.Components[Polygon2DComponentName]; ok {
		res, err := resolveMesh2DComponent(co.ID, Polygon2DComponentName, raw)
		if err != nil {
			return nil, err
		}
		ptsRaw, _ := res["points"].([][2]float64)
		pts, err := pointListToVec2(co.ID, Polygon2DComponentName, "points", ptsRaw)
		if err != nil {
			return nil, err
		}
		return pts, nil
	}
	for _, comp := range []string{Collider2DComponentName, Trigger2DComponentName} {
		raw, ok := co.Components[comp]
		if !ok {
			continue
		}
		res, err := resolvePhysicsComponent(co.ID, comp, raw)
		if err != nil {
			return nil, err
		}
		if shape := res["shape"].(string); shape != "box" {
			return nil, vcamConfinerError(vcamID, fmt.Sprintf("confiner object %q has a %s %q shape; a 2D confiner takes a box collider or a polygon2d outline", co.ID, comp, shape))
		}
		hw := float32(res["width"].(float64)) * 0.5
		hh := float32(res["height"].(float64)) * 0.5
		if hw <= 0 || hh <= 0 {
			return nil, vcamConfinerError(vcamID, fmt.Sprintf("confiner object %q %s box has no area", co.ID, comp))
		}
		cx := float32(res["offsetX"].(float64))
		cy := float32(res["offsetY"].(float64))
		return boxCorners2D(cx, cy, hw, hh), nil
	}
	return boxCorners2D(0, 0, 0.5, 0.5), nil
}

func boxCorners2D(cx, cy, hw, hh float32) []math2d.Vec2 {
	return []math2d.Vec2{
		{X: cx - hw, Y: cy - hh},
		{X: cx + hw, Y: cy - hh},
		{X: cx + hw, Y: cy + hh},
		{X: cx - hw, Y: cy + hh},
	}
}

// axisAlignedRect returns the rectangle pts outline when they are the four corners of an axis-aligned rectangle with an area, in order around it.
func axisAlignedRect(pts []core.Point) (core.Bounds, bool) {
	if len(pts) != 4 {
		return core.Bounds{}, false
	}
	minX, maxX := float64(pts[0].X), float64(pts[0].X)
	minY, maxY := float64(pts[0].Y), float64(pts[0].Y)
	for _, p := range pts[1:] {
		minX, maxX = min(minX, float64(p.X)), max(maxX, float64(p.X))
		minY, maxY = min(minY, float64(p.Y)), max(maxY, float64(p.Y))
	}
	if !(maxX > minX) || !(maxY > minY) || !isFinite64(maxX-minX) || !isFinite64(maxY-minY) {
		return core.Bounds{}, false
	}
	tol := 1e-5 * max(maxX-minX, maxY-minY)
	for i, p := range pts {
		q := pts[(i+1)%4]
		sameX := math.Abs(float64(p.X-q.X)) <= tol
		sameY := math.Abs(float64(p.Y-q.Y)) <= tol
		if sameX == sameY {
			return core.Bounds{}, false
		}
		onX := math.Abs(float64(p.X)-minX) <= tol || math.Abs(float64(p.X)-maxX) <= tol
		onY := math.Abs(float64(p.Y)-minY) <= tol || math.Abs(float64(p.Y)-maxY) <= tol
		if !onX || !onY {
			return core.Bounds{}, false
		}
	}
	return core.Bounds{
		Origin: core.Point{X: core.Points(minX), Y: core.Points(minY)},
		Size:   core.Size{Width: core.Points(maxX - minX), Height: core.Points(maxY - minY)},
	}, true
}

// intersectBounds returns the overlap of a and b, and false when they do not overlap with an area.
func intersectBounds(a, b core.Bounds) (core.Bounds, bool) {
	minX := max(a.Origin.X, b.Origin.X)
	minY := max(a.Origin.Y, b.Origin.Y)
	maxX := min(a.Origin.X+a.Size.Width, b.Origin.X+b.Size.Width)
	maxY := min(a.Origin.Y+a.Size.Height, b.Origin.Y+b.Size.Height)
	if !(maxX > minX) || !(maxY > minY) {
		return core.Bounds{}, false
	}
	return core.Bounds{
		Origin: core.Point{X: minX, Y: minY},
		Size:   core.Size{Width: maxX - minX, Height: maxY - minY},
	}, true
}

// clipPolygonToBounds returns the part of the convex polygon poly inside b, which is empty or has no area when they do not overlap.
func clipPolygonToBounds(poly []core.Point, b core.Bounds) []core.Point {
	minX, minY := float64(b.Origin.X), float64(b.Origin.Y)
	maxX, maxY := minX+float64(b.Size.Width), minY+float64(b.Size.Height)
	// Each edge of b keeps the points p with nx*p.X + ny*p.Y <= d.
	edges := [4]struct{ nx, ny, d float64 }{
		{-1, 0, -minX},
		{1, 0, maxX},
		{0, -1, -minY},
		{0, 1, maxY},
	}
	cur := poly
	for _, e := range edges {
		next := make([]core.Point, 0, len(cur)+1)
		for i := range cur {
			a, c := cur[(i+len(cur)-1)%len(cur)], cur[i]
			da := e.nx*float64(a.X) + e.ny*float64(a.Y) - e.d
			dc := e.nx*float64(c.X) + e.ny*float64(c.Y) - e.d
			if (da > 0) != (dc > 0) {
				t := da / (da - dc)
				next = append(next, core.Point{X: a.X + core.Points(t)*(c.X-a.X), Y: a.Y + core.Points(t)*(c.Y-a.Y)})
			}
			if dc <= 0 {
				next = append(next, c)
			}
		}
		cur = next
		if len(cur) == 0 {
			break
		}
	}
	return cur
}

// buildConfiner3D builds the Confiner3D of a 3D vcam from its confiner object, or returns nil when spec.Confiner is empty.
//
// The volume is the convex hull of the object's path3d points, else the convex hull of its collider3d or trigger3d convex shape (the object's mesh or model, loaded through opts.FileResolver), else the oriented box its transform scales (with depth as the Z extent when set), all placed by the object's world transform.
func (s *VCamSystem) buildConfiner3D(o *ObjectDoc, spec VCamSpec, opts VCamBuildOptions) (*camera.Confiner3D, error) {
	if spec.Confiner == "" {
		return nil, nil
	}
	co, err := s.confinerObject(o.ID, spec.Confiner)
	if err != nil {
		return nil, err
	}
	cwt, _ := s.resolveWorldTransform3D(co.ID)

	points, err := confinerHullPoints3D(o.ID, co, cwt, opts)
	if err != nil {
		return nil, err
	}
	var confiner *camera.Confiner3D
	if points != nil {
		confiner, err = camera.NewConvexHullConfiner3D(points)
		if err != nil {
			return nil, vcamConfinerError(o.ID, fmt.Sprintf("confiner object %q points: %v", co.ID, err))
		}
	} else {
		hx := float32(math.Abs(float64(co.EffectiveScaleX()))) * 0.5
		hy := float32(math.Abs(float64(co.EffectiveScaleY()))) * 0.5
		hz := float32(math.Abs(float64(co.EffectiveScaleZ()))) * 0.5
		if co.Depth > 0 {
			hz = co.Depth * 0.5
		}
		confiner = camera.NewOrientedBoxConfiner3D(cwt.Pos, cwt.Rot, math3d.Vec3{X: hx, Y: hy, Z: hz})
	}
	confiner.Smoothing = spec.ConfinerSmoothing
	return confiner, nil
}

// confinerHullPoints3D returns the world-space points whose convex hull is the confiner volume, or nil when the confiner object describes a box.
func confinerHullPoints3D(vcamID string, co *ObjectDoc, world math3d.Transform, opts VCamBuildOptions) ([]math3d.Vec3, error) {
	if co.Path3D != nil {
		mat := world.ToMat4()
		pts := make([]math3d.Vec3, len(co.Path3D.Points))
		for i, pt := range co.Path3D.Points {
			pts[i] = mat.TransformPoint(math3d.Vec3{X: pt.P[0], Y: pt.P[1], Z: pt.P[2]})
		}
		return pts, nil
	}
	for _, comp := range []string{Collider3DComponentName, Trigger3DComponentName} {
		raw, ok := co.Components[comp]
		if !ok {
			continue
		}
		res, err := resolvePhysicsComponent(co.ID, comp, raw)
		if err != nil {
			return nil, err
		}
		if res["shape"].(string) != "convex" {
			continue
		}
		if shapes, _ := res["shapes"].([]map[string]any); len(shapes) > 0 {
			continue
		}
		if decompose, _ := res["decompose"].(bool); decompose {
			// The confiner is one convex volume: hull the whole mesh rather than its convex decomposition, whose compound shape has no single hull.
			res = maps.Clone(res)
			res["decompose"] = false
		}
		absScale := func(v float32) float32 {
			if a := float32(math.Abs(float64(v))); a > 0 {
				return a
			}
			return 1
		}
		sx, sy, sz := absScale(world.Scale.X), absScale(world.Scale.Y), absScale(world.Scale.Z)
		center := physics3d.Vec3{
			X: float32(res["offsetX"].(float64)) * sx,
			Y: float32(res["offsetY"].(float64)) * sy,
			Z: float32(res["offsetZ"].(float64)) * sz,
		}
		qLocal := colliderLocalRot3D(res)
		var resolver any
		if opts.FileResolver != nil {
			resolver = opts.FileResolver
		}
		shape, err := buildConvexHull3D(co, comp, res, sx, sy, sz, center, qLocal, newPhysics3DAssetCache(resolver))
		if err != nil {
			return nil, vcamConfinerError(vcamID, fmt.Sprintf("confiner object %q: %v", co.ID, err))
		}
		verts := shape.Hull.Vertices()
		pts := make([]math3d.Vec3, len(verts))
		for i, v := range verts {
			local := center.Add(rotateLocalVec3D(qLocal, v))
			pts[i] = world.Pos.Add(world.Rot.RotateVec3(math3d.Vec3{X: local.X, Y: local.Y, Z: local.Z}))
		}
		return pts, nil
	}
	return nil, nil
}
