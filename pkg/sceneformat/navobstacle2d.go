package sceneformat

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind/navbake"
	"github.com/nsgo-dev/nsgo/core"
)

// NavObstacle2DComponentName is the built-in 2D dynamic navigation obstacle component key in scene YAML files.
const NavObstacle2DComponentName = "nav_obstacle2d"

// DefaultNavTileSize2D is the default square tile size in world units used for BuiltScene.TiledNavMesh2D
// when nav_obstacle2d components are present and no navregion2d sets a positive tileSize.
const DefaultNavTileSize2D float32 = 64

// maxNavTileCount2D caps the number of tiles a single BuiltScene.TiledNavMesh2D build may span
// so tiny tileSize values cannot allocate unbounded tiles or hang scene builds.
const maxNavTileCount2D int64 = 65536

var (
	navObstacle2DShapes = []string{"box", "circle", "polygon"}
	navObstacle2DModes  = []string{"carve", "mark"}
)

// IsNavObstacle2DComponent reports whether name is the built-in 2D dynamic navigation obstacle component type.
func IsNavObstacle2DComponent(name string) bool {
	return name == NavObstacle2DComponentName
}

// NavObstacle2DComponent returns the ComponentType schema for the built-in "nav_obstacle2d" component.
func NavObstacle2DComponent() ComponentType {
	return ComponentType{
		Name: NavObstacle2DComponentName,
		Doc:  "2D dynamic navigation obstacle (box, circle, or polygon) that incrementally carves or marks touched tiles on BuiltScene.TiledNavMesh2D.",
		Fields: []Field{
			{Name: "shape", Kind: FieldString, Default: "box", Enum: navObstacle2DShapes, Doc: `Obstacle geometry: "box", "circle", or "polygon".`},
			{Name: "width", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1, Doc: "Local box width in world units (> 0, shape: box)."},
			{Name: "height", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1, Doc: "Local box height in world units (> 0, shape: box)."},
			{Name: "radius", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1, Doc: "Local circle radius in world units (> 0, shape: circle)."},
			{Name: "points", Kind: FieldPointList, Doc: "Local [x, y] vertices of a closed polygon obstacle (at least 3 vertices, shape: polygon)."},
			{Name: "offsetX", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Local horizontal offset from the object origin."},
			{Name: "offsetY", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Local vertical offset from the object origin."},
			{Name: "margin", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1, Doc: "Optional outward inflation in world units (>= 0)."},
			{Name: "mode", Kind: FieldString, Default: "carve", Enum: navObstacle2DModes, Doc: `Obstacle mode: "carve" (cuts a hole out of walkable polygons) or "mark" (splits and tags covered polygons with area/flags).`},
			{Name: "area", Kind: FieldInt, Default: 0, Min: Float64(0), Max: Float64(255), Step: 1, Doc: "Navigation area ID (pathfind.NavArea, 0..255) applied in mark mode."},
			{Name: "flags", Kind: FieldInt, Default: 0, Min: Float64(0), Max: Float64(math.MaxUint32), Step: 1, Doc: "Optional traversal flag bitmask (pathfind.NavFlags) applied in mark mode (0 defaults to NavFlagDisabled when area is also 0)."},
			{Name: "avoidanceEnabled", Kind: FieldBool, Default: false, Doc: "Marks this obstacle for local avoidance queries alongside navmesh carving or marking."},
			{Name: "enabled", Kind: FieldBool, Default: true, Doc: "Applies this dynamic obstacle to BuiltScene.TiledNavMesh2D when true."},
		},
	}
}

// RegisterNavObstacle2DComponent registers the built-in "nav_obstacle2d" component type on reg.
func RegisterNavObstacle2DComponent(reg *ComponentRegistry) error {
	return reg.Register(NavObstacle2DComponent())
}

// NavObstacle2DComponentRegistry returns a new ComponentRegistry pre-populated with the built-in "nav_obstacle2d" component.
func NavObstacle2DComponentRegistry() *ComponentRegistry {
	reg := NewComponentRegistry()
	if err := RegisterNavObstacle2DComponent(reg); err != nil {
		panic(err)
	}
	return reg
}

var (
	builtinNavObstacle2DOnce sync.Once
	builtinNavObstacle2DReg  *ComponentRegistry
)

func getBuiltinNavObstacle2DReg() *ComponentRegistry {
	builtinNavObstacle2DOnce.Do(func() {
		builtinNavObstacle2DReg = NavObstacle2DComponentRegistry()
	})
	return builtinNavObstacle2DReg
}

func resolveNavObstacle2DComponent(objID string, raw any) (map[string]any, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, &ComponentError{
			Object:    objID,
			Component: NavObstacle2DComponentName,
			Msg:       fmt.Sprintf("must be a mapping of fields, got %s", describeValue(raw)),
		}
	}
	res, err := getBuiltinNavObstacle2DReg().Resolve(NavObstacle2DComponentName, m)
	if err != nil {
		if ce, ok := err.(*ComponentError); ok {
			ce.Object = objID
		}
		return nil, err
	}
	if err := checkNavObstacle2DResolved(objID, m, res); err != nil {
		return nil, err
	}
	return res, nil
}

func checkNavObstacle2DCrossFields(objID string, raw any) error {
	_, err := resolveNavObstacle2DComponent(objID, raw)
	return err
}

func checkNavObstacle2DResolved(objID string, raw, res map[string]any) error {
	if _, hasShape := raw["shape"]; !hasShape {
		return &ComponentError{
			Object:    objID,
			Component: NavObstacle2DComponentName,
			Field:     "shape",
			Msg:       `must set shape to "box", "circle", or "polygon"`,
		}
	}
	shape := res["shape"].(string)
	width := float32(res["width"].(float64))
	height := float32(res["height"].(float64))
	radius := float32(res["radius"].(float64))
	ox := float32(res["offsetX"].(float64))
	oy := float32(res["offsetY"].(float64))
	margin := float32(res["margin"].(float64))
	if !isFinite64(float64(ox)) {
		return &ComponentError{Object: objID, Component: NavObstacle2DComponentName, Field: "offsetX", Msg: "offsetX overflows float32"}
	}
	if !isFinite64(float64(oy)) {
		return &ComponentError{Object: objID, Component: NavObstacle2DComponentName, Field: "offsetY", Msg: "offsetY overflows float32"}
	}
	if !isFinite64(float64(margin)) || margin < 0 {
		return &ComponentError{Object: objID, Component: NavObstacle2DComponentName, Field: "margin", Msg: "margin must be a finite float32 >= 0"}
	}
	switch shape {
	case "box":
		if !isFinite64(float64(width)) || !(width > 0) {
			return &ComponentError{Object: objID, Component: NavObstacle2DComponentName, Field: "width", Msg: `shape "box" requires finite width > 0`}
		}
		if !isFinite64(float64(height)) || !(height > 0) {
			return &ComponentError{Object: objID, Component: NavObstacle2DComponentName, Field: "height", Msg: `shape "box" requires finite height > 0`}
		}
	case "circle":
		if !isFinite64(float64(radius)) || !(radius > 0) {
			return &ComponentError{Object: objID, Component: NavObstacle2DComponentName, Field: "radius", Msg: `shape "circle" requires finite radius > 0`}
		}
	case "polygon":
		pts, _ := res["points"].([][2]float64)
		if len(pts) < 3 {
			return &ComponentError{Object: objID, Component: NavObstacle2DComponentName, Field: "points", Msg: `shape "polygon" requires at least 3 [x, y] vertices`}
		}
		corePts := make([]core.Point, len(pts))
		for i, lp := range pts {
			lx, ly := float32(lp[0]), float32(lp[1])
			if !isFinite64(float64(lx)) || !isFinite64(float64(ly)) {
				return &ComponentError{Object: objID, Component: NavObstacle2DComponentName, Field: "points", Msg: fmt.Sprintf("point %d overflows float32", i)}
			}
			corePts[i] = core.Point{X: core.Points(lx), Y: core.Points(ly)}
		}
		if normalizeNavPolyWinding(corePts) == nil {
			return &ComponentError{Object: objID, Component: NavObstacle2DComponentName, Field: "points", Msg: `shape "polygon" must have non-zero area`}
		}
	default:
		return &ComponentError{Object: objID, Component: NavObstacle2DComponentName, Field: "shape", Msg: fmt.Sprintf("unknown shape %q", shape)}
	}
	return nil
}

// NavObstacle2DDebug describes a resolved nav_obstacle2d component in local and world space.
type NavObstacle2DDebug struct {
	ObjectID         string
	Shape            string
	Width            float32
	Height           float32
	Radius           float32
	Points           [][2]float64
	OffsetX          float32
	OffsetY          float32
	Margin           float32
	Mode             string
	Area             pathfind.NavArea
	Flags            pathfind.NavFlags
	AvoidanceEnabled bool
	Enabled          bool
	// Obstacle is the world-space pathfind.NavObstacle ready for TiledNavMesh.AddObstacle or UpdateObstacle.
	Obstacle pathfind.NavObstacle
	// ValidObstacle reports whether Obstacle has non-degenerate world geometry under the object's transform.
	ValidObstacle bool
}

// ExtractNavObstacle2D resolves a nav_obstacle2d component from o at world (or o's local transform when world is nil).
func ExtractNavObstacle2D(o *ObjectDoc, world *math2d.Affine) (NavObstacle2DDebug, bool, error) {
	if o == nil || len(o.Components) == 0 {
		return NavObstacle2DDebug{}, false, nil
	}
	raw, ok := o.Components[NavObstacle2DComponentName]
	if !ok {
		return NavObstacle2DDebug{}, false, nil
	}
	res, err := resolveNavObstacle2DComponent(o.ID, raw)
	if err != nil {
		return NavObstacle2DDebug{}, false, err
	}
	m := o.LocalTransform()
	if world != nil {
		m = *world
	}
	pts, _ := res["points"].([][2]float64)
	dbg := NavObstacle2DDebug{
		ObjectID:         o.ID,
		Shape:            res["shape"].(string),
		Width:            float32(res["width"].(float64)),
		Height:           float32(res["height"].(float64)),
		Radius:           float32(res["radius"].(float64)),
		Points:           slices.Clone(pts),
		OffsetX:          float32(res["offsetX"].(float64)),
		OffsetY:          float32(res["offsetY"].(float64)),
		Margin:           float32(res["margin"].(float64)),
		Mode:             res["mode"].(string),
		Area:             pathfind.NavArea(res["area"].(int)),
		Flags:            pathfind.NavFlags(res["flags"].(int)),
		AvoidanceEnabled: res["avoidanceEnabled"].(bool),
		Enabled:          res["enabled"].(bool),
	}
	obs, valid, err := buildNavObstacle2DFromDebug(o.ID, dbg, m)
	if err != nil {
		return NavObstacle2DDebug{}, false, err
	}
	dbg.Obstacle = obs
	dbg.ValidObstacle = valid
	return dbg, true, nil
}

// ExtractBuiltNavObstacles2D extracts all authored "nav_obstacle2d" components from visible world-space
// layers of scene in deterministic document order.
func ExtractBuiltNavObstacles2D(scene *BuiltScene) ([]NavObstacle2DDebug, error) {
	if scene == nil {
		return nil, nil
	}
	var out []NavObstacle2DDebug
	var walk func(objs []*BuiltObject) error
	walk = func(objs []*BuiltObject) error {
		for _, bo := range objs {
			if bo == nil || bo.Doc == nil {
				continue
			}
			if _, has := bo.Doc.Components[NavObstacle2DComponentName]; has {
				dbg, ok, err := ExtractNavObstacle2D(bo.Doc, &bo.World)
				if err != nil {
					return err
				}
				if ok {
					out = append(out, dbg)
				}
			}
			if len(bo.Children) > 0 {
				if err := walk(bo.Children); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, layer := range scene.Layers {
		if !layer.Visible || layer.Space != SpaceWorld {
			continue
		}
		if err := walk(layer.Objects); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func buildNavObstacle2DFromDebug(objID string, dbg NavObstacle2DDebug, world math2d.Affine) (pathfind.NavObstacle, bool, error) {
	mode := pathfind.NavObstacleCarve
	if dbg.Mode == "mark" {
		mode = pathfind.NavObstacleMark
	}
	obs := pathfind.NavObstacle{
		Mode:   mode,
		Margin: dbg.Margin,
		Area:   dbg.Area,
		Flags:  dbg.Flags,
	}

	colXLen := math.Hypot(float64(world.A), float64(world.B))
	colYLen := math.Hypot(float64(world.C), float64(world.D))
	if !isFinite64(colXLen) || !isFinite64(colYLen) {
		return pathfind.NavObstacle{}, false, fmt.Errorf("sceneformat: object %q component %q world transform overflows float32", objID, NavObstacle2DComponentName)
	}
	dotXY := float64(world.A)*float64(world.C) + float64(world.B)*float64(world.D)
	orthogonal := colXLen > 1e-6 && colYLen > 1e-6 && math.Abs(dotXY) <= 1e-5*colXLen*colYLen

	switch dbg.Shape {
	case "box":
		if colXLen <= 1e-6 || colYLen <= 1e-6 {
			return pathfind.NavObstacle{}, false, nil
		}
		if orthogonal {
			center := world.TransformPoint(math2d.V2(dbg.OffsetX, dbg.OffsetY))
			hw := float32(float64(dbg.Width) * 0.5 * colXLen)
			hh := float32(float64(dbg.Height) * 0.5 * colYLen)
			if !isFinite64(float64(center.X)) || !isFinite64(float64(center.Y)) || !isFinite64(float64(hw)) || !isFinite64(float64(hh)) {
				return pathfind.NavObstacle{}, false, fmt.Errorf("sceneformat: object %q component %q world box overflows float32", objID, NavObstacle2DComponentName)
			}
			if hw <= 1e-6 || hh <= 1e-6 {
				return pathfind.NavObstacle{}, false, nil
			}
			obs.Kind = pathfind.NavObstacleBox
			obs.Center = core.Point{X: core.Points(center.X), Y: core.Points(center.Y)}
			obs.HalfExtents = core.Point{X: core.Points(hw), Y: core.Points(hh)}
			obs.Angle = float32(math.Atan2(float64(world.B), float64(world.A)))
			return obs, true, nil
		}
		hw, hh := dbg.Width*0.5, dbg.Height*0.5
		corners := [4]math2d.Vec2{
			{X: dbg.OffsetX - hw, Y: dbg.OffsetY - hh},
			{X: dbg.OffsetX + hw, Y: dbg.OffsetY - hh},
			{X: dbg.OffsetX + hw, Y: dbg.OffsetY + hh},
			{X: dbg.OffsetX - hw, Y: dbg.OffsetY + hh},
		}
		verts := make([]core.Point, 4)
		for i, c := range corners {
			wp := world.TransformPoint(c)
			if !isFinite64(float64(wp.X)) || !isFinite64(float64(wp.Y)) {
				return pathfind.NavObstacle{}, false, fmt.Errorf("sceneformat: object %q component %q world box corner %d overflows float32", objID, NavObstacle2DComponentName, i)
			}
			verts[i] = core.Point{X: core.Points(wp.X), Y: core.Points(wp.Y)}
		}
		verts = normalizeNavPolyWinding(verts)
		if verts == nil {
			return pathfind.NavObstacle{}, false, nil
		}
		obs.Kind = pathfind.NavObstaclePolygon
		obs.Vertices = verts
		return obs, true, nil

	case "circle":
		if colXLen <= 1e-6 || colYLen <= 1e-6 {
			return pathfind.NavObstacle{}, false, nil
		}
		uniform := orthogonal && math.Abs(colXLen-colYLen) <= 1e-5*max(colXLen, colYLen)
		if uniform {
			center := world.TransformPoint(math2d.V2(dbg.OffsetX, dbg.OffsetY))
			r := float32(float64(dbg.Radius) * colXLen)
			if !isFinite64(float64(center.X)) || !isFinite64(float64(center.Y)) || !isFinite64(float64(r)) {
				return pathfind.NavObstacle{}, false, fmt.Errorf("sceneformat: object %q component %q world circle overflows float32", objID, NavObstacle2DComponentName)
			}
			if r <= 1e-6 {
				return pathfind.NavObstacle{}, false, nil
			}
			obs.Kind = pathfind.NavObstacleCircle
			obs.Center = core.Point{X: core.Points(center.X), Y: core.Points(center.Y)}
			obs.Radius = r
			return obs, true, nil
		}
		// Non-uniformly scaled or sheared circle becomes an ellipse polygon in world space.
		const segs = 16
		rOuter := float64(dbg.Radius) / math.Cos(math.Pi/segs)
		verts := make([]core.Point, segs)
		for i := range segs {
			ang := 2 * math.Pi * float64(i) / segs
			lx := float32(float64(dbg.OffsetX) + rOuter*math.Cos(ang))
			ly := float32(float64(dbg.OffsetY) + rOuter*math.Sin(ang))
			wp := world.TransformPoint(math2d.V2(lx, ly))
			if !isFinite64(float64(wp.X)) || !isFinite64(float64(wp.Y)) {
				return pathfind.NavObstacle{}, false, fmt.Errorf("sceneformat: object %q component %q world ellipse vertex %d overflows float32", objID, NavObstacle2DComponentName, i)
			}
			verts[i] = core.Point{X: core.Points(wp.X), Y: core.Points(wp.Y)}
		}
		verts = normalizeNavPolyWinding(verts)
		if verts == nil {
			return pathfind.NavObstacle{}, false, nil
		}
		obs.Kind = pathfind.NavObstaclePolygon
		obs.Vertices = verts
		return obs, true, nil

	case "polygon":
		verts := make([]core.Point, len(dbg.Points))
		for i, lp := range dbg.Points {
			px := dbg.OffsetX + float32(lp[0])
			py := dbg.OffsetY + float32(lp[1])
			if !isFinite64(float64(px)) || !isFinite64(float64(py)) {
				return pathfind.NavObstacle{}, false, fmt.Errorf("sceneformat: object %q component %q point %d with offset overflows float32", objID, NavObstacle2DComponentName, i)
			}
			wp := world.TransformPoint(math2d.V2(px, py))
			if !isFinite64(float64(wp.X)) || !isFinite64(float64(wp.Y)) {
				return pathfind.NavObstacle{}, false, fmt.Errorf("sceneformat: object %q component %q world point %d overflows float32", objID, NavObstacle2DComponentName, i)
			}
			verts[i] = core.Point{X: core.Points(wp.X), Y: core.Points(wp.Y)}
		}
		verts = normalizeNavPolyWinding(verts)
		if verts == nil {
			return pathfind.NavObstacle{}, false, nil
		}
		obs.Kind = pathfind.NavObstaclePolygon
		obs.Vertices = verts
		return obs, true, nil
	}
	return pathfind.NavObstacle{}, false, nil
}

type navObstacle2DState struct {
	id  pathfind.NavObstacleID
	obs pathfind.NavObstacle
}

type stagedNavObstacle2D struct {
	id  string
	obs pathfind.NavObstacle
}

func cloneNavObstacle2D(obs pathfind.NavObstacle) pathfind.NavObstacle {
	if len(obs.Vertices) > 0 {
		obs.Vertices = slices.Clone(obs.Vertices)
	}
	return obs
}

func navObstacle2DEqual(a, b pathfind.NavObstacle) bool {
	if a.Kind != b.Kind || a.Mode != b.Mode || a.Center != b.Center ||
		a.HalfExtents != b.HalfExtents || a.Angle != b.Angle ||
		a.Radius != b.Radius || a.Segments != b.Segments ||
		a.Margin != b.Margin || a.Area != b.Area || a.Flags != b.Flags {
		return false
	}
	return slices.Equal(a.Vertices, b.Vertices)
}

func (s *BuiltScene) effectiveNavTileSize2D() float32 {
	if s != nil && s.navTileSize2D > 0 {
		return s.navTileSize2D
	}
	return DefaultNavTileSize2D
}

func validateNavTileSpan2D(mesh *navbake.Mesh, tileSize float32) error {
	if mesh == nil || len(mesh.Polygons) == 0 {
		return nil
	}
	ts := float64(tileSize)
	if !isFinite64(ts) || !(ts > 0) {
		return fmt.Errorf("sceneformat: navregion2d tileSize %v must be a positive finite number", tileSize)
	}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, poly := range mesh.Polygons {
		for _, pt := range poly {
			x, y := float64(pt.X), float64(pt.Y)
			if x < minX {
				minX = x
			}
			if y < minY {
				minY = y
			}
			if x > maxX {
				maxX = x
			}
			if y > maxY {
				maxY = y
			}
		}
	}
	if !isFinite64(minX) || !isFinite64(minY) || !isFinite64(maxX) || !isFinite64(maxY) {
		return nil
	}
	dx := math.Floor(maxX/ts) - math.Floor(minX/ts) + 1
	dy := math.Floor(maxY/ts) - math.Floor(minY/ts) + 1
	if !isFinite64(dx) || !isFinite64(dy) || dx > float64(maxNavTileCount2D) || dy > float64(maxNavTileCount2D) || dx*dy > float64(maxNavTileCount2D) {
		return fmt.Errorf("sceneformat: navregion2d tileSize %v spans too many tiles (max %d)", tileSize, maxNavTileCount2D)
	}
	return nil
}

func (s *BuiltScene) ensureTiledNavMesh2D() *pathfind.TiledNavMesh {
	if s == nil {
		return nil
	}
	if s.TiledNavMesh2D != nil {
		return s.TiledNavMesh2D
	}
	if s.NavBake2D == nil {
		return nil
	}
	ts := s.effectiveNavTileSize2D()
	if err := validateNavTileSpan2D(s.NavBake2D, ts); err != nil {
		return nil
	}
	s.TiledNavMesh2D = s.NavBake2D.TiledNavMesh(ts)
	return s.TiledNavMesh2D
}

// NavObstacleID2D returns the live pathfind.NavObstacleID registered on BuiltScene.TiledNavMesh2D
// for objectID, or (0, false) if objectID does not currently have an active dynamic obstacle.
func (s *BuiltScene) NavObstacleID2D(objectID string) (pathfind.NavObstacleID, bool) {
	if s == nil || len(s.navObstacles2D) == 0 {
		return 0, false
	}
	st, ok := s.navObstacles2D[objectID]
	if !ok {
		return 0, false
	}
	return st.id, true
}

func (s *BuiltScene) registerNavObstacles2D(entries []stagedNavObstacle2D) {
	if s == nil || len(entries) == 0 {
		return
	}
	tm := s.ensureTiledNavMesh2D()
	if tm == nil {
		return
	}
	if s.navObstacles2D == nil {
		s.navObstacles2D = make(map[string]navObstacle2DState, len(entries))
	}
	tm.Batch(func() {
		for _, item := range entries {
			if prev, exists := s.navObstacles2D[item.id]; exists {
				if !navObstacle2DEqual(prev.obs, item.obs) {
					if tm.UpdateObstacle(prev.id, item.obs) {
						s.navObstacles2D[item.id] = navObstacle2DState{
							id:  prev.id,
							obs: cloneNavObstacle2D(item.obs),
						}
					}
				}
				continue
			}
			if obsID, ok := tm.AddObstacle(item.obs); ok {
				s.navObstacles2D[item.id] = navObstacle2DState{
					id:  obsID,
					obs: cloneNavObstacle2D(item.obs),
				}
			}
		}
	})
}

func (s *BuiltScene) removeNavObstacle2D(objectID string) {
	if s == nil || s.TiledNavMesh2D == nil || len(s.navObstacles2D) == 0 {
		return
	}
	st, exists := s.navObstacles2D[objectID]
	if !exists {
		return
	}
	delete(s.navObstacles2D, objectID)
	s.TiledNavMesh2D.RemoveObstacle(st.id)
}

func (s *BuiltScene) syncNavObstacle2DObject(bo *BuiltObject) {
	if s == nil || bo == nil || bo.Doc == nil {
		return
	}
	_, hasComp := bo.Doc.Components[NavObstacle2DComponentName]
	prev, tracked := s.navObstacles2D[bo.ID]
	if !hasComp && !tracked {
		return
	}
	layer := s.Layer(bo.Layer)
	layerActive := layer != nil && layer.Visible && layer.Space == SpaceWorld
	if !hasComp || !layerActive || !bo.Active() || bo.isDead() {
		if tracked && s.TiledNavMesh2D != nil {
			delete(s.navObstacles2D, bo.ID)
			s.TiledNavMesh2D.RemoveObstacle(prev.id)
		}
		return
	}
	dbg, ok, err := ExtractNavObstacle2D(bo.Doc, &bo.World)
	if err != nil || !ok || !dbg.Enabled || !dbg.ValidObstacle {
		if tracked && s.TiledNavMesh2D != nil {
			delete(s.navObstacles2D, bo.ID)
			s.TiledNavMesh2D.RemoveObstacle(prev.id)
		}
		return
	}
	tm := s.ensureTiledNavMesh2D()
	if tm == nil {
		return
	}
	if tracked {
		if navObstacle2DEqual(prev.obs, dbg.Obstacle) {
			return
		}
		if tm.UpdateObstacle(prev.id, dbg.Obstacle) {
			s.navObstacles2D[bo.ID] = navObstacle2DState{
				id:  prev.id,
				obs: cloneNavObstacle2D(dbg.Obstacle),
			}
		}
		return
	}
	if s.navObstacles2D == nil {
		s.navObstacles2D = make(map[string]navObstacle2DState)
	}
	if obsID, added := tm.AddObstacle(dbg.Obstacle); added {
		s.navObstacles2D[bo.ID] = navObstacle2DState{
			id:  obsID,
			obs: cloneNavObstacle2D(dbg.Obstacle),
		}
	}
}

func (s *BuiltScene) hasTrackedOrAuthoredNavObstacle2D(bo *BuiltObject) bool {
	if s == nil || bo == nil {
		return false
	}
	if bo.Doc != nil {
		if _, ok := bo.Doc.Components[NavObstacle2DComponentName]; ok {
			return true
		}
	}
	if len(s.navObstacles2D) > 0 {
		if _, ok := s.navObstacles2D[bo.ID]; ok {
			return true
		}
	}
	for _, c := range bo.Children {
		if s.hasTrackedOrAuthoredNavObstacle2D(c) {
			return true
		}
	}
	return false
}

// SyncNavObstacles2D incrementally synchronizes all built-in nav_obstacle2d components on visible
// world-space layers of s against s.TiledNavMesh2D inside a single TiledNavMesh.Batch, updating
// only tiles touched by added, moved, rotated, scaled, toggled, or removed obstacles without
// running a full navbake.Bake.
func (s *BuiltScene) SyncNavObstacles2D() error {
	if s == nil {
		return nil
	}
	desired := make(map[string]pathfind.NavObstacle)
	var desiredOrder []string
	hasAnyObs := false

	var walk func(objs []*BuiltObject) error
	walk = func(objs []*BuiltObject) error {
		for _, bo := range objs {
			if bo == nil || bo.Doc == nil || bo.isDead() {
				continue
			}
			if _, has := bo.Doc.Components[NavObstacle2DComponentName]; has {
				dbg, ok, err := ExtractNavObstacle2D(bo.Doc, &bo.World)
				if err != nil {
					return err
				}
				if ok {
					hasAnyObs = true
					if dbg.Enabled && bo.Active() && dbg.ValidObstacle {
						desired[bo.ID] = dbg.Obstacle
						desiredOrder = append(desiredOrder, bo.ID)
					}
				}
			}
			if len(bo.Children) > 0 {
				if err := walk(bo.Children); err != nil {
					return err
				}
			}
		}
		return nil
	}

	for _, layer := range s.Layers {
		if !layer.Visible || layer.Space != SpaceWorld {
			continue
		}
		if err := walk(layer.Objects); err != nil {
			return err
		}
	}

	if s.TiledNavMesh2D == nil {
		if !hasAnyObs || s.NavBake2D == nil {
			return nil
		}
		s.ensureTiledNavMesh2D()
	}
	tm := s.TiledNavMesh2D
	if tm == nil {
		return nil
	}
	if s.navObstacles2D == nil && len(desired) > 0 {
		s.navObstacles2D = make(map[string]navObstacle2DState, len(desired))
	}

	var toRemove []string
	for id := range s.navObstacles2D {
		if _, keep := desired[id]; !keep {
			toRemove = append(toRemove, id)
		}
	}
	slices.Sort(toRemove)

	tm.Batch(func() {
		for _, id := range toRemove {
			st := s.navObstacles2D[id]
			delete(s.navObstacles2D, id)
			tm.RemoveObstacle(st.id)
		}
		for _, id := range desiredOrder {
			nextObs := desired[id]
			if prev, exists := s.navObstacles2D[id]; exists {
				if !navObstacle2DEqual(prev.obs, nextObs) {
					if tm.UpdateObstacle(prev.id, nextObs) {
						s.navObstacles2D[id] = navObstacle2DState{
							id:  prev.id,
							obs: cloneNavObstacle2D(nextObs),
						}
					}
				}
				continue
			}
			if obsID, ok := tm.AddObstacle(nextObs); ok {
				s.navObstacles2D[id] = navObstacle2DState{
					id:  obsID,
					obs: cloneNavObstacle2D(nextObs),
				}
			}
		}
	})
	return nil
}

func wrapNav2DComponentErr(compName string, err error, p []string, where string) error {
	var ce *ComponentError
	if errors.As(err, &ce) {
		if ce.Field != "" {
			return fieldErr(at(p, ce.Field), "sceneformat: %s %s.%s: %s", where, compName, ce.Field, ce.Msg)
		}
		return fieldErr(p, "sceneformat: %s %s: %s", where, compName, ce.Msg)
	}
	return fieldErr(p, "sceneformat: %s %s: %v", where, compName, err)
}

// validateNav2DComponents validates built-in navregion2d, nav_obstacle2d, and nav_link components
// during SceneDoc validation (including overrides), even when Parse is called without an explicit ComponentRegistry.
func validateNav2DComponents(doc *SceneDoc, reg *ComponentRegistry) error {
	if doc == nil {
		return nil
	}
	skipNavRegion := reg != nil && reg.lookup(NavRegion2DComponentName) != nil
	skipNavObstacle := reg != nil && reg.lookup(NavObstacle2DComponentName) != nil
	skipNavLink := reg != nil && reg.lookup(NavLinkComponentName) != nil

	checkMap := func(id string, comps map[string]any, compPath []string, where string, skipRegion, skipObs, skipLink bool) error {
		if len(comps) == 0 {
			return nil
		}
		if !skipRegion {
			if raw, has := comps[NavRegion2DComponentName]; has {
				if _, err := resolveNavRegion2DComponent(id, raw); err != nil {
					return wrapNav2DComponentErr(NavRegion2DComponentName, err, at(compPath, NavRegion2DComponentName), where)
				}
			}
		}
		if !skipObs {
			if raw, has := comps[NavObstacle2DComponentName]; has {
				if _, err := resolveNavObstacle2DComponent(id, raw); err != nil {
					return wrapNav2DComponentErr(NavObstacle2DComponentName, err, at(compPath, NavObstacle2DComponentName), where)
				}
			}
		}
		if !skipLink {
			if raw, has := comps[NavLinkComponentName]; has {
				if _, err := decodeNavLink(id, raw); err != nil {
					return wrapNav2DComponentErr(NavLinkComponentName, err, at(compPath, NavLinkComponentName), where)
				}
			}
		}
		return nil
	}

	if len(doc.Overrides) > 0 {
		for _, id := range slices.Sorted(maps.Keys(doc.Overrides)) {
			if err := checkMap(id, doc.Overrides[id].Components, []string{"overrides", id, "components"}, fmt.Sprintf("override %q", id), false, false, false); err != nil {
				return err
			}
		}
	}

	var visit func(layerName string, base []string, objs []ObjectDoc) error
	visit = func(layerName string, base []string, objs []ObjectDoc) error {
		for i := range objs {
			o := &objs[i]
			if len(o.Components) == 0 && len(o.Overrides) == 0 && len(o.Children) == 0 {
				continue
			}
			op := append(base, smallItoa(i))
			if len(o.Components) > 0 {
				where := fmt.Sprintf("layer %q object %q", layerName, o.ID)
				if err := checkMap(o.ID, o.Components, at(op, "components"), where, skipNavRegion, skipNavObstacle, skipNavLink); err != nil {
					return err
				}
			}
			if len(o.Overrides) > 0 {
				for _, id := range slices.Sorted(maps.Keys(o.Overrides)) {
					if len(o.Overrides[id].Components) == 0 {
						continue
					}
					ovWhere := fmt.Sprintf("layer %q object %q override %q", layerName, o.ID, id)
					if err := checkMap(o.ID+"/"+id, o.Overrides[id].Components, at(op, "overrides", id, "components"), ovWhere, false, false, false); err != nil {
						return err
					}
				}
			}
			if len(o.Children) > 0 {
				if err := visit(layerName, append(op, "children"), o.Children); err != nil {
					return err
				}
			}
		}
		return nil
	}

	for li := range doc.Layers {
		l := &doc.Layers[li]
		if err := visit(l.Name, []string{"layers", smallItoa(li), "objects"}, l.Objects); err != nil {
			return err
		}
	}
	return nil
}
