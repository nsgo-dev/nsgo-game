package editor

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// ShapeHandleKind identifies what part of a component shape field a 2D viewport handle edits.
type ShapeHandleKind int

const (
	// ShapeHandleNone is no handle.
	ShapeHandleNone ShapeHandleKind = iota
	// ShapeHandlePoint moves a FieldPoint's (x, y).
	ShapeHandlePoint
	// ShapeHandleRectCenter moves a FieldRect's position without resizing it.
	ShapeHandleRectCenter
	// ShapeHandleRectN moves the top edge of a FieldRect.
	ShapeHandleRectN
	// ShapeHandleRectE moves the right edge of a FieldRect.
	ShapeHandleRectE
	// ShapeHandleRectS moves the bottom edge of a FieldRect.
	ShapeHandleRectS
	// ShapeHandleRectW moves the left edge of a FieldRect.
	ShapeHandleRectW
	// ShapeHandleRectNE moves the top-right corner of a FieldRect.
	ShapeHandleRectNE
	// ShapeHandleRectSE moves the bottom-right corner of a FieldRect.
	ShapeHandleRectSE
	// ShapeHandleRectSW moves the bottom-left corner of a FieldRect.
	ShapeHandleRectSW
	// ShapeHandleRectNW moves the top-left corner of a FieldRect.
	ShapeHandleRectNW
	// ShapeHandleCircleCenter moves a FieldCircle's center.
	ShapeHandleCircleCenter
	// ShapeHandleCircleRadius adjusts a FieldCircle's radius from a cardinal rim handle.
	ShapeHandleCircleRadius
	// ShapeHandlePolygonVertex moves vertex Index of a FieldPolygon.
	ShapeHandlePolygonVertex
	// ShapeHandlePolygonMidpoint inserts a new vertex on the edge from Index to (Index+1)%N of a FieldPolygon.
	ShapeHandlePolygonMidpoint
	// ShapeHandleBezierAnchor moves anchor Index of a FieldBezierPoints curve while preserving relative in/out tangents.
	ShapeHandleBezierAnchor
	// ShapeHandleBezierIn moves the incoming tangent handle of knot Index of a FieldBezierPoints curve (mirrored by default, independent with Alt).
	ShapeHandleBezierIn
	// ShapeHandleBezierOut moves the outgoing tangent handle of knot Index of a FieldBezierPoints curve (mirrored by default, independent with Alt).
	ShapeHandleBezierOut
	// ShapeHandleBezierInsert subdivides cubic Bézier segment Index at parameter Param via De Casteljau subdivision.
	ShapeHandleBezierInsert
)

// String returns a human-readable name for k.
func (k ShapeHandleKind) String() string {
	switch k {
	case ShapeHandlePoint:
		return "Point"
	case ShapeHandleRectCenter:
		return "Rect Center"
	case ShapeHandleRectN:
		return "Rect N"
	case ShapeHandleRectE:
		return "Rect E"
	case ShapeHandleRectS:
		return "Rect S"
	case ShapeHandleRectW:
		return "Rect W"
	case ShapeHandleRectNE:
		return "Rect NE"
	case ShapeHandleRectSE:
		return "Rect SE"
	case ShapeHandleRectSW:
		return "Rect SW"
	case ShapeHandleRectNW:
		return "Rect NW"
	case ShapeHandleCircleCenter:
		return "Circle Center"
	case ShapeHandleCircleRadius:
		return "Circle Radius"
	case ShapeHandlePolygonVertex:
		return "Polygon Vertex"
	case ShapeHandlePolygonMidpoint:
		return "Polygon Midpoint"
	case ShapeHandleBezierAnchor:
		return "Bezier Anchor"
	case ShapeHandleBezierIn:
		return "Bezier In Handle"
	case ShapeHandleBezierOut:
		return "Bezier Out Handle"
	case ShapeHandleBezierInsert:
		return "Bezier Insert"
	default:
		return "None"
	}
}

// ShapeHandle2D describes one interactive handle on a component shape field of the selected object.
type ShapeHandle2D struct {
	ObjectID  string
	Component string
	Field     string
	Kind      ShapeHandleKind
	// Index is the vertex/knot index for polygon or Bézier anchor/tangent handles, the segment index for midpoint/insert handles, or 0..3 for cardinal circle radius handles (+X, +Y, -X, -Y).
	Index int
	// Param is the cubic Bézier segment parameter in (0, 1) for ShapeHandleBezierInsert.
	Param float64
	// Pos is the handle's position in canvas points.
	Pos math2d.Vec2
}

// DrawnShape2D describes one component shape field rendered in the 2D viewport.
type DrawnShape2D struct {
	ObjectID  string
	Component string
	Field     string
	Kind      sceneformat.FieldKind
	Selected  bool
	Value     any
	// Points holds the shape's canvas-space control points: 1 point for FieldPoint, 4 corners for FieldRect, center + rim sample points for FieldCircle, or all vertices for FieldPolygon.
	Points []math2d.Vec2
}

const (
	shapeHandleHalf    float32 = 5
	shapeHandlePick    float32 = 7
	shapeMidHalf       float32 = 4
	circleSegments             = 48
	bezierSegmentSteps         = 24
	bezierPickSamples          = 32
	minPolygonVerts            = 3
	minBezierPoints            = 2
)

type selectedBezierKnot struct {
	objectID  string
	component string
	field     string
	index     int
}

type shapeDragState struct {
	active       bool
	objectID     string
	component    string
	field        string
	space        sceneformat.Space
	parallaxX    float32
	parallaxY    float32
	handle       ShapeHandle2D
	hadComps     bool
	compExisted  bool
	fieldExisted bool
	origVal      any
	startShape   any
	current      any
	grabLocal    math2d.Vec2
	inserted     bool
	changed      bool
	// Override snapshot when dragging a shape handle on an instanced or inherited object.
	overrideInfo     ObjectOverrideInfo
	overrideOld      sceneformat.ObjectOverride
	overrideHadOld   bool
	overrideWasNil   bool
	overridePrevVer  int
	overrideBaseComp map[string]any
}

// SetShowAllShapes toggles whether the 2D viewport draws shape component fields of all visible objects (true) or only the selected object (false).
func (e *Editor) SetShowAllShapes(show bool) {
	if e == nil || e.ShowAllShapes == show {
		return
	}
	e.ShowAllShapes = show
	e.notify()
}

func isEditablePointListField(compName string, f sceneformat.Field) bool {
	return f.Kind == sceneformat.FieldPointList && f.Name == "points" && sceneformat.IsMesh2DComponent(compName)
}

func isEditableShapeField(compName string, f sceneformat.Field) bool {
	return f.Kind.IsShape() || f.Kind == sceneformat.FieldBezierPoints || isEditablePointListField(compName, f)
}

func (e *Editor) isClosedBezierComponent(obj *sceneformat.ObjectDoc, compName string) bool {
	if obj != nil && obj.Components != nil {
		if m, ok := obj.Components[compName].(map[string]any); ok && m != nil {
			if raw, exists := m["closed"]; exists {
				closed, _ := raw.(bool)
				return closed
			}
		}
	}
	if ct, ok := e.lookupComponentType(compName); ok {
		if cf, ok := ct.Field("closed"); ok && cf.Kind == sceneformat.FieldBool {
			def, _ := cf.Default.(bool)
			return def
		}
	}
	return false
}

func isOpenPointListComponent(obj *sceneformat.ObjectDoc, compName string) bool {
	if compName != sceneformat.Line2DComponentName || obj == nil || obj.Components == nil {
		return false
	}
	m, ok := obj.Components[compName].(map[string]any)
	if !ok || m == nil {
		return true
	}
	closed, _ := m["closed"].(bool)
	return !closed
}

func (e *Editor) shapeFieldValue(obj *sceneformat.ObjectDoc, compName string, f sceneformat.Field) (any, bool) {
	if obj == nil {
		return nil, false
	}
	rawComp, ok := obj.Components[compName]
	if !ok {
		return nil, false
	}
	var val any
	if m, ok := rawComp.(map[string]any); ok {
		if v, exists := m[f.Name]; exists {
			val = v
		}
	}
	if val == nil {
		val = f.Default
	}
	switch f.Kind {
	case sceneformat.FieldPoint:
		p, err := sceneformat.ParsePoint(val)
		if err != nil {
			return nil, false
		}
		return p, true
	case sceneformat.FieldRect:
		r, err := sceneformat.ParseRect(val)
		if err != nil {
			return nil, false
		}
		return r, true
	case sceneformat.FieldCircle:
		c, err := sceneformat.ParseCircle(val)
		if err != nil {
			return nil, false
		}
		return c, true
	case sceneformat.FieldPolygon:
		pts, err := sceneformat.ParsePolygon(val)
		if err != nil {
			return nil, false
		}
		return pts, true
	case sceneformat.FieldPointList:
		if !isEditablePointListField(compName, f) {
			return nil, false
		}
		pts := pointListFromAny(val)
		if len(pts) == 0 {
			return nil, false
		}
		return pts, true
	case sceneformat.FieldBezierPoints:
		pts, err := sceneformat.ParseBezierPoints(val)
		if err != nil || len(pts) == 0 {
			return nil, false
		}
		return pts, true
	default:
		return nil, false
	}
}

type objectShapeEntry struct {
	bo        *sceneformat.BuiltObject
	space     sceneformat.Space
	parallaxX float32
	parallaxY float32
	toCanvas  math2d.Affine
	component string
	field     sceneformat.Field
	value     any
	selected  bool
}

func (e *Editor) collectVisibleShapes(scene *sceneformat.BuiltScene) []objectShapeEntry {
	if e == nil || scene == nil || e.playing || e.ViewMode != ViewMode2D {
		return nil
	}
	var out []objectShapeEntry
	visitObj := func(bo *sceneformat.BuiltObject, space sceneformat.Space, px, py float32, selected bool) {
		if bo == nil || bo.Doc == nil || len(bo.Doc.Components) == 0 {
			return
		}
		m := e.layerAffineFor(space, px, py).Mul(bo.World)
		for _, compName := range sortedMapKeys(bo.Doc.Components) {
			ct, ok := e.lookupComponentType(compName)
			if !ok {
				continue
			}
			for _, f := range ct.Fields {
				if !isEditableShapeField(compName, f) {
					continue
				}
				val, ok := e.shapeFieldValue(bo.Doc, compName, f)
				if !ok {
					continue
				}
				out = append(out, objectShapeEntry{
					bo:        bo,
					space:     space,
					parallaxX: px,
					parallaxY: py,
					toCanvas:  m,
					component: compName,
					field:     f,
					value:     val,
					selected:  selected,
				})
			}
		}
	}

	if !e.ShowAllShapes {
		if e.SelectedID == "" {
			return nil
		}
		bo := scene.Object(e.SelectedID)
		if bo == nil || viewFlagged(e.hidden, bo) {
			return nil
		}
		space := sceneformat.SpaceWorld
		var px, py float32 = 1, 1
		if layer := scene.Layer(bo.Layer); layer != nil {
			if !layer.Visible {
				return nil
			}
			space = layer.Space
			px, py = layer.ParallaxX, layer.ParallaxY
		}
		visitObj(bo, space, px, py, true)
		return out
	}

	// Draw non-selected objects first, then the selected object last so it renders on top.
	var selectedBO *sceneformat.BuiltObject
	var selectedSpace sceneformat.Space
	var selectedPX, selectedPY float32 = 1, 1
	for _, layer := range scene.Layers {
		if !layer.Visible {
			continue
		}
		var walk func(objs []*sceneformat.BuiltObject, hidden bool)
		walk = func(objs []*sceneformat.BuiltObject, hidden bool) {
			for _, bo := range objs {
				h := hidden || e.hidden[bo.ID]
				if !h {
					if bo.ID == e.SelectedID {
						selectedBO = bo
						selectedSpace = layer.Space
						selectedPX, selectedPY = layer.ParallaxX, layer.ParallaxY
					} else {
						visitObj(bo, layer.Space, layer.ParallaxX, layer.ParallaxY, false)
					}
				}
				walk(bo.Children, h)
			}
		}
		walk(layer.Objects, false)
	}
	if selectedBO != nil {
		visitObj(selectedBO, selectedSpace, selectedPX, selectedPY, true)
	}
	return out
}

// VisibleShapes2D returns the component shapes currently drawn in the 2D viewport in draw order.
func (e *Editor) VisibleShapes2D() []DrawnShape2D {
	scene := e.ActiveScene()
	entries := e.collectVisibleShapes(scene)
	if len(entries) == 0 {
		return nil
	}
	out := make([]DrawnShape2D, 0, len(entries))
	for _, ent := range entries {
		var pts []math2d.Vec2
		switch v := ent.value.(type) {
		case sceneformat.Point:
			pts = []math2d.Vec2{ent.toCanvas.TransformPoint(math2d.Vec2{X: float32(v.X), Y: float32(v.Y)})}
		case sceneformat.Rect:
			x0, y0 := float32(v.X), float32(v.Y)
			x1, y1 := float32(v.X+v.Width), float32(v.Y+v.Height)
			pts = []math2d.Vec2{
				ent.toCanvas.TransformPoint(math2d.Vec2{X: x0, Y: y0}),
				ent.toCanvas.TransformPoint(math2d.Vec2{X: x1, Y: y0}),
				ent.toCanvas.TransformPoint(math2d.Vec2{X: x1, Y: y1}),
				ent.toCanvas.TransformPoint(math2d.Vec2{X: x0, Y: y1}),
			}
		case sceneformat.Circle:
			pts = circleCanvasPoints(ent.toCanvas, v)
		case []sceneformat.Point:
			pts = make([]math2d.Vec2, len(v))
			for i, p := range v {
				pts[i] = ent.toCanvas.TransformPoint(math2d.Vec2{X: float32(p.X), Y: float32(p.Y)})
			}
		case [][2]float64:
			pts = make([]math2d.Vec2, len(v))
			for i, p := range v {
				pts[i] = ent.toCanvas.TransformPoint(math2d.Vec2{X: float32(p[0]), Y: float32(p[1])})
			}
		case []sceneformat.PathPoint2D:
			pts = bezierCanvasPoints(ent.toCanvas, v, e.isClosedBezierComponent(ent.bo.Doc, ent.component))
		}
		out = append(out, DrawnShape2D{
			ObjectID:  ent.bo.ID,
			Component: ent.component,
			Field:     ent.field.Name,
			Kind:      ent.field.Kind,
			Selected:  ent.selected,
			Value:     cloneAny(ent.value),
			Points:    pts,
		})
	}
	return out
}

func circleCanvasPoints(m math2d.Affine, c sceneformat.Circle) []math2d.Vec2 {
	if c.Radius <= 0 {
		return []math2d.Vec2{m.TransformPoint(math2d.Vec2{X: float32(c.X), Y: float32(c.Y)})}
	}
	pts := make([]math2d.Vec2, circleSegments)
	for i := range circleSegments {
		angle := 2 * math.Pi * float64(i) / circleSegments
		lx := float32(c.X + c.Radius*math.Cos(angle))
		ly := float32(c.Y + c.Radius*math.Sin(angle))
		pts[i] = m.TransformPoint(math2d.Vec2{X: lx, Y: ly})
	}
	return pts
}

func bezierSegmentCount(n int, closed bool) int {
	if n < 2 {
		return 0
	}
	if closed {
		return n
	}
	return n - 1
}

func evalCubicBezier64(p0, p1, p2, p3 [2]float64, t float64) [2]float64 {
	u := 1 - t
	uu := u * u
	tt := t * t
	uuu := uu * u
	ttt := tt * t
	return [2]float64{
		uuu*p0[0] + 3*uu*t*p1[0] + 3*u*tt*p2[0] + ttt*p3[0],
		uuu*p0[1] + 3*uu*t*p1[1] + 3*u*tt*p2[1] + ttt*p3[1],
	}
}

func bezierSegmentLocalControlPoints(pts []sceneformat.PathPoint2D, seg int) (p0, p1, p2, p3 [2]float64) {
	a := pts[seg]
	b := pts[(seg+1)%len(pts)]
	p0 = [2]float64{a.X, a.Y}
	p1 = [2]float64{a.X + a.OutX, a.Y + a.OutY}
	p2 = [2]float64{b.X + b.InX, b.Y + b.InY}
	p3 = [2]float64{b.X, b.Y}
	return p0, p1, p2, p3
}

func bezierCanvasPoints(m math2d.Affine, pts []sceneformat.PathPoint2D, closed bool) []math2d.Vec2 {
	if len(pts) == 0 {
		return nil
	}
	if len(pts) == 1 {
		return []math2d.Vec2{m.TransformPoint(math2d.Vec2{X: float32(pts[0].X), Y: float32(pts[0].Y)})}
	}
	segs := bezierSegmentCount(len(pts), closed)
	out := make([]math2d.Vec2, 0, segs*bezierSegmentSteps+1)
	for seg := range segs {
		p0, p1, p2, p3 := bezierSegmentLocalControlPoints(pts, seg)
		startK := 0
		if seg > 0 {
			startK = 1
		}
		for k := startK; k <= bezierSegmentSteps; k++ {
			t := float64(k) / float64(bezierSegmentSteps)
			pt := evalCubicBezier64(p0, p1, p2, p3, t)
			out = append(out, m.TransformPoint(math2d.Vec2{X: float32(pt[0]), Y: float32(pt[1])}))
		}
	}
	return out
}

// subdivideBezierPoints splits segment seg of pts at parameter t in (0, 1) using exact De Casteljau
// subdivision, updating the neighboring out/in handles and inserting the new point at seg+1 so the
// curve geometry is mathematically identical before and after insertion.
func subdivideBezierPoints(pts []sceneformat.PathPoint2D, closed bool, seg int, t float64) ([]sceneformat.PathPoint2D, int, bool) {
	segs := bezierSegmentCount(len(pts), closed)
	if seg < 0 || seg >= segs || math.IsNaN(t) || math.IsInf(t, 0) || t <= 0 || t >= 1 || len(pts) >= sceneformat.MaxPath2DPoints {
		return nil, -1, false
	}
	lerp := func(a, b [2]float64, s float64) [2]float64 {
		return [2]float64{a[0] + (b[0]-a[0])*s, a[1] + (b[1]-a[1])*s}
	}
	p0, p1, p2, p3 := bezierSegmentLocalControlPoints(pts, seg)
	q0 := lerp(p0, p1, t)
	q1 := lerp(p1, p2, t)
	q2 := lerp(p2, p3, t)
	r0 := lerp(q0, q1, t)
	r1 := lerp(q1, q2, t)
	sPt := lerp(r0, r1, t)

	out := slices.Clone(pts)
	nextIdx := (seg + 1) % len(pts)
	out[seg].OutX = normZero(q0[0] - p0[0])
	out[seg].OutY = normZero(q0[1] - p0[1])
	out[nextIdx].InX = normZero(q2[0] - p3[0])
	out[nextIdx].InY = normZero(q2[1] - p3[1])

	inserted := sceneformat.PathPoint2D{
		X:    normZero(sPt[0]),
		Y:    normZero(sPt[1]),
		InX:  normZero(r0[0] - sPt[0]),
		InY:  normZero(r0[1] - sPt[1]),
		OutX: normZero(r1[0] - sPt[0]),
		OutY: normZero(r1[1] - sPt[1]),
	}
	insertAt := seg + 1
	out = slices.Insert(out, insertAt, inserted)
	return out, insertAt, true
}

func closestPointOnCubicBezierCanvas(c0, c1, c2, c3 [2]float64, target math2d.Vec2) (bestT float64, bestPos math2d.Vec2, bestDist float32) {
	tx, ty := float64(target.X), float64(target.Y)
	distSqAt := func(t float64) (float64, [2]float64) {
		p := evalCubicBezier64(c0, c1, c2, c3, t)
		dx, dy := p[0]-tx, p[1]-ty
		return dx*dx + dy*dy, p
	}
	const minT, maxT = 0.02, 0.98
	bestT = 0.5
	bestD2 := math.MaxFloat64
	for i := range bezierPickSamples + 1 {
		t := minT + (maxT-minT)*float64(i)/float64(bezierPickSamples)
		d2, _ := distSqAt(t)
		if d2 < bestD2 {
			bestD2 = d2
			bestT = t
		}
	}
	// Golden-section refinement around the closest coarse sample.
	step := (maxT - minT) / float64(bezierPickSamples)
	lo := max(minT, bestT-step)
	hi := min(maxT, bestT+step)
	const invPhi = 0.6180339887498949
	const invPhi2 = 0.3819660112501051
	c := lo + invPhi2*(hi-lo)
	d := lo + invPhi*(hi-lo)
	fc, _ := distSqAt(c)
	fd, _ := distSqAt(d)
	for range 16 {
		if fc < fd {
			hi = d
			d = c
			fd = fc
			c = lo + invPhi2*(hi-lo)
			fc, _ = distSqAt(c)
		} else {
			lo = c
			c = d
			fc = fd
			d = lo + invPhi*(hi-lo)
			fd, _ = distSqAt(d)
		}
	}
	bestT = 0.5 * (lo + hi)
	d2, pos := distSqAt(bestT)
	return bestT, math2d.Vec2{X: float32(pos[0]), Y: float32(pos[1])}, float32(math.Sqrt(d2))
}

func (e *Editor) shapeHandlesEnabled() bool {
	return e != nil && !e.playing && !e.HistoryPreviewActive() && !e.pivotMode2D && e.ViewMode == ViewMode2D &&
		(e.Tool == ToolSelect || e.Tool == ToolMove) &&
		e.SelectedID != "" && !e.viewportFrozen(e.SelectedID)
}

// ShapeHandles2D returns all interactive 2D viewport handles for the selected object's component shape fields.
func (e *Editor) ShapeHandles2D() []ShapeHandle2D {
	if !e.shapeHandlesEnabled() {
		return nil
	}
	scene := e.ActiveScene()
	if scene == nil {
		return nil
	}
	bo := scene.Object(e.SelectedID)
	if bo == nil || bo.Doc == nil || len(bo.Doc.Components) == 0 {
		return nil
	}
	space := sceneformat.SpaceWorld
	var px, py float32 = 1, 1
	if layer := scene.Layer(bo.Layer); layer != nil {
		if !layer.Visible {
			return nil
		}
		space = layer.Space
		px, py = layer.ParallaxX, layer.ParallaxY
	}
	m := e.layerAffineFor(space, px, py).Mul(bo.World)
	originCanvas := m.TransformPoint(math2d.Vec2{})
	centerMinDist := gizmoCenterHalf + shapeHandleHalf

	var out []ShapeHandle2D
	for _, compName := range sortedMapKeys(bo.Doc.Components) {
		ct, ok := e.lookupComponentType(compName)
		if !ok {
			continue
		}
		for _, f := range ct.Fields {
			if !isEditableShapeField(compName, f) {
				continue
			}
			val, ok := e.shapeFieldValue(bo.Doc, compName, f)
			if !ok {
				continue
			}
			add := func(kind ShapeHandleKind, idx int, lx, ly float64) {
				p := m.TransformPoint(math2d.Vec2{X: float32(lx), Y: float32(ly)})
				if !isFiniteVec(p) {
					return
				}
				out = append(out, ShapeHandle2D{
					ObjectID:  bo.ID,
					Component: compName,
					Field:     f.Name,
					Kind:      kind,
					Index:     idx,
					Pos:       p,
				})
			}
			switch v := val.(type) {
			case sceneformat.Point:
				add(ShapeHandlePoint, 0, v.X, v.Y)
			case sceneformat.Rect:
				cx, cy := v.X+v.Width/2, v.Y+v.Height/2
				cp := m.TransformPoint(math2d.Vec2{X: float32(cx), Y: float32(cy)})
				if isFiniteVec(cp) && vecLen(cp.Sub(originCanvas)) > centerMinDist {
					add(ShapeHandleRectCenter, 0, cx, cy)
				}
				add(ShapeHandleRectNW, 0, v.X, v.Y)
				add(ShapeHandleRectNE, 0, v.X+v.Width, v.Y)
				add(ShapeHandleRectSE, 0, v.X+v.Width, v.Y+v.Height)
				add(ShapeHandleRectSW, 0, v.X, v.Y+v.Height)
				add(ShapeHandleRectN, 0, cx, v.Y)
				add(ShapeHandleRectE, 0, v.X+v.Width, cy)
				add(ShapeHandleRectS, 0, cx, v.Y+v.Height)
				add(ShapeHandleRectW, 0, v.X, cy)
			case sceneformat.Circle:
				cp := m.TransformPoint(math2d.Vec2{X: float32(v.X), Y: float32(v.Y)})
				if isFiniteVec(cp) && vecLen(cp.Sub(originCanvas)) > centerMinDist {
					add(ShapeHandleCircleCenter, 0, v.X, v.Y)
				}
				if v.Radius > 0 {
					add(ShapeHandleCircleRadius, 0, v.X+v.Radius, v.Y)
					add(ShapeHandleCircleRadius, 1, v.X, v.Y+v.Radius)
					add(ShapeHandleCircleRadius, 2, v.X-v.Radius, v.Y)
					add(ShapeHandleCircleRadius, 3, v.X, v.Y-v.Radius)
				} else {
					add(ShapeHandleCircleRadius, 0, v.X, v.Y)
				}
			case []sceneformat.Point:
				for i, pt := range v {
					add(ShapeHandlePolygonVertex, i, pt.X, pt.Y)
				}
				if len(v) >= 2 {
					edgeCount := len(v)
					if edgeCount == 2 {
						edgeCount = 1
					}
					for i := range edgeCount {
						a := v[i]
						b := v[(i+1)%len(v)]
						add(ShapeHandlePolygonMidpoint, i, (a.X+b.X)/2, (a.Y+b.Y)/2)
					}
				}
			case [][2]float64:
				for i, pt := range v {
					add(ShapeHandlePolygonVertex, i, pt[0], pt[1])
				}
				if len(v) >= 2 {
					edgeCount := len(v)
					if isOpenPointListComponent(bo.Doc, compName) || edgeCount == 2 {
						edgeCount = len(v) - 1
					}
					for i := range edgeCount {
						a := v[i]
						b := v[(i+1)%len(v)]
						add(ShapeHandlePolygonMidpoint, i, (a[0]+b[0])/2, (a[1]+b[1])/2)
					}
				}
			case []sceneformat.PathPoint2D:
				closed := e.isClosedBezierComponent(bo.Doc, compName)
				for i, pt := range v {
					add(ShapeHandleBezierAnchor, i, pt.X, pt.Y)
					draggingIn := e.shapeDrag.active &&
						e.shapeDrag.objectID == bo.ID &&
						e.shapeDrag.component == compName &&
						e.shapeDrag.field == f.Name &&
						e.shapeDrag.handle.Kind == ShapeHandleBezierIn &&
						e.shapeDrag.handle.Index == i
					if pt.InX != 0 || pt.InY != 0 || draggingIn {
						add(ShapeHandleBezierIn, i, pt.X+pt.InX, pt.Y+pt.InY)
					}
					draggingOut := e.shapeDrag.active &&
						e.shapeDrag.objectID == bo.ID &&
						e.shapeDrag.component == compName &&
						e.shapeDrag.field == f.Name &&
						e.shapeDrag.handle.Kind == ShapeHandleBezierOut &&
						e.shapeDrag.handle.Index == i
					if pt.OutX != 0 || pt.OutY != 0 || draggingOut {
						add(ShapeHandleBezierOut, i, pt.X+pt.OutX, pt.Y+pt.OutY)
					}
				}
				if len(v) < sceneformat.MaxPath2DPoints {
					segs := bezierSegmentCount(len(v), closed)
					for seg := range segs {
						p0, p1, p2, p3 := bezierSegmentLocalControlPoints(v, seg)
						mid := evalCubicBezier64(p0, p1, p2, p3, 0.5)
						p := m.TransformPoint(math2d.Vec2{X: float32(mid[0]), Y: float32(mid[1])})
						if !isFiniteVec(p) {
							continue
						}
						out = append(out, ShapeHandle2D{
							ObjectID:  bo.ID,
							Component: compName,
							Field:     f.Name,
							Kind:      ShapeHandleBezierInsert,
							Index:     seg,
							Param:     0.5,
							Pos:       p,
						})
					}
				}
			}
		}
	}
	return out
}

func shapeHandlePriority(k ShapeHandleKind) int {
	switch k {
	case ShapeHandlePolygonMidpoint:
		return 1
	case ShapeHandleRectCenter, ShapeHandleCircleCenter:
		return 2
	case ShapeHandleBezierInsert:
		return 3
	default:
		return 0
	}
}

// PickShapeHandle2D returns the interactive shape handle under canvas point (x, y), or false when none is hit.
func (e *Editor) PickShapeHandle2D(x, y float32) (ShapeHandle2D, bool) {
	if !isFiniteFloat32(x) || !isFiniteFloat32(y) {
		return ShapeHandle2D{}, false
	}
	handles := e.ShapeHandles2D()
	if len(handles) == 0 {
		return ShapeHandle2D{}, false
	}
	p := math2d.Vec2{X: x, Y: y}
	bestIdx := -1
	bestPrio := 99
	bestDist := float32(math.MaxFloat32)
	for i, h := range handles {
		// Bezier curve insertion is tested continuously along every segment below so clicks anywhere on the curve get the exact parameter t.
		if h.Kind == ShapeHandleBezierInsert {
			continue
		}
		d := vecLen(p.Sub(h.Pos))
		if d > shapeHandlePick {
			continue
		}
		prio := shapeHandlePriority(h.Kind)
		if bestIdx < 0 || prio < bestPrio || (prio == bestPrio && d < bestDist) {
			bestIdx = i
			bestPrio = prio
			bestDist = d
		}
	}
	if bestIdx >= 0 {
		return handles[bestIdx], true
	}
	if h, ok := e.pickBezierCurveInsertHandle2D(x, y); ok {
		return h, true
	}
	return ShapeHandle2D{}, false
}

func (e *Editor) pickBezierCurveInsertHandle2D(x, y float32) (ShapeHandle2D, bool) {
	if !e.shapeHandlesEnabled() {
		return ShapeHandle2D{}, false
	}
	scene := e.ActiveScene()
	if scene == nil {
		return ShapeHandle2D{}, false
	}
	bo := scene.Object(e.SelectedID)
	if bo == nil || bo.Doc == nil || len(bo.Doc.Components) == 0 {
		return ShapeHandle2D{}, false
	}
	space := sceneformat.SpaceWorld
	var px, py float32 = 1, 1
	if layer := scene.Layer(bo.Layer); layer != nil {
		if !layer.Visible {
			return ShapeHandle2D{}, false
		}
		space = layer.Space
		px, py = layer.ParallaxX, layer.ParallaxY
	}
	m := e.layerAffineFor(space, px, py).Mul(bo.World)
	target := math2d.Vec2{X: x, Y: y}
	var best ShapeHandle2D
	bestDist := float32(math.MaxFloat32)
	found := false

	for _, compName := range sortedMapKeys(bo.Doc.Components) {
		ct, ok := e.lookupComponentType(compName)
		if !ok {
			continue
		}
		closed := e.isClosedBezierComponent(bo.Doc, compName)
		for _, f := range ct.Fields {
			if f.Kind != sceneformat.FieldBezierPoints {
				continue
			}
			val, ok := e.shapeFieldValue(bo.Doc, compName, f)
			if !ok {
				continue
			}
			pts, ok := val.([]sceneformat.PathPoint2D)
			if !ok || len(pts) < 2 || len(pts) >= sceneformat.MaxPath2DPoints {
				continue
			}
			segs := bezierSegmentCount(len(pts), closed)
			for seg := range segs {
				p0, p1, p2, p3 := bezierSegmentLocalControlPoints(pts, seg)
				tf := func(q [2]float64) [2]float64 {
					v := m.TransformPoint(math2d.Vec2{X: float32(q[0]), Y: float32(q[1])})
					return [2]float64{float64(v.X), float64(v.Y)}
				}
				c0, c1, c2, c3 := tf(p0), tf(p1), tf(p2), tf(p3)
				t, pos, dist := closestPointOnCubicBezierCanvas(c0, c1, c2, c3, target)
				if !isFiniteVec(pos) || dist > shapeHandlePick {
					continue
				}
				if !found || dist < bestDist {
					found = true
					bestDist = dist
					best = ShapeHandle2D{
						ObjectID:  bo.ID,
						Component: compName,
						Field:     f.Name,
						Kind:      ShapeHandleBezierInsert,
						Index:     seg,
						Param:     t,
						Pos:       pos,
					}
				}
			}
		}
	}
	return best, found
}

// DraggingShape2D reports whether a 2D viewport component shape handle drag is currently active.
func (e *Editor) DraggingShape2D() bool {
	return e != nil && e.shapeDrag.active
}

// ActiveShapeHandle2D returns the handle currently being dragged, or false if no shape drag is active.
func (e *Editor) ActiveShapeHandle2D() (ShapeHandle2D, bool) {
	if e == nil || !e.shapeDrag.active {
		return ShapeHandle2D{}, false
	}
	return e.shapeDrag.handle, true
}

func (e *Editor) objectToLocalAffine(objectID string, space sceneformat.Space, px, py float32) (math2d.Affine, bool) {
	scene := e.ActiveScene()
	if scene == nil {
		return math2d.Affine{}, false
	}
	bo := scene.Object(objectID)
	if bo == nil {
		return math2d.Affine{}, false
	}
	return e.layerAffineFor(space, px, py).Mul(bo.World).Invert()
}

// BeginShapeDrag2D starts dragging a component shape handle at canvas point (x, y).
// Dragging a polygon edge midpoint inserts a new vertex at that edge and drags it as a single undoable SetComponentField step.
// Dragging a Bézier curve point inserts a new control point via De Casteljau subdivision and drags it as a single undoable step.
func (e *Editor) BeginShapeDrag2D(x, y float32) (ShapeHandle2D, bool) {
	if e == nil || e.shapeDrag.active || !e.shapeHandlesEnabled() || !isFiniteFloat32(x) || !isFiniteFloat32(y) {
		return ShapeHandle2D{}, false
	}
	h, ok := e.PickShapeHandle2D(x, y)
	if !ok {
		return ShapeHandle2D{}, false
	}
	obj, layerName := e.FindResolvedObject(h.ObjectID)
	if obj == nil || layerName == "" || e.checkAgentTouchLock(h.ObjectID) != nil {
		return ShapeHandle2D{}, false
	}
	ct, ok := e.lookupComponentType(h.Component)
	if !ok {
		return ShapeHandle2D{}, false
	}
	f, ok := ct.Field(h.Field)
	if !ok || !isEditableShapeField(h.Component, f) {
		return ShapeHandle2D{}, false
	}
	startVal, ok := e.shapeFieldValue(obj, h.Component, f)
	if !ok {
		return ShapeHandle2D{}, false
	}
	space, px, py := e.layerSpaceAndParallax(layerName)
	inv, ok := e.objectToLocalAffine(h.ObjectID, space, px, py)
	if !ok {
		return ShapeHandle2D{}, false
	}
	grabLocal := inv.TransformPoint(math2d.Vec2{X: x, Y: y})
	if !isFiniteVec(grabLocal) {
		return ShapeHandle2D{}, false
	}

	info := e.ObjectOverrideInfo(h.ObjectID)
	var (
		oldOv     sceneformat.ObjectOverride
		hadOld    bool
		wasNilMap bool
		prevVer   int
		baseComp  map[string]any
	)
	if info.Origin != ObjectLocal {
		if e.BuildErr != nil {
			e.report(e.BuildErr)
			return ShapeHandle2D{}, false
		}
		var okOv bool
		oldOv, hadOld, wasNilMap, okOv = e.currentOverrideFor(e.Doc, info)
		if !okOv {
			return ShapeHandle2D{}, false
		}
		prevVer = e.Doc.Version
		if obj.Components != nil {
			if raw, exists := obj.Components[h.Component]; exists {
				if m, okMap := raw.(map[string]any); okMap {
					baseComp = cloneMap(m)
				}
			}
		}
	}

	hadComps := obj.Components != nil
	var compExisted, fieldExisted bool
	var origVal any
	if obj.Components != nil {
		if raw, exists := obj.Components[h.Component]; exists {
			compExisted = true
			if m, ok := raw.(map[string]any); ok {
				if fv, fExists := m[h.Field]; fExists {
					fieldExisted = true
					origVal = cloneAny(fv)
				}
			}
		}
	}

	st := shapeDragState{
		active:           true,
		objectID:         h.ObjectID,
		component:        h.Component,
		field:            h.Field,
		space:            space,
		parallaxX:        px,
		parallaxY:        py,
		handle:           h,
		hadComps:         hadComps,
		compExisted:      compExisted,
		fieldExisted:     fieldExisted,
		origVal:          origVal,
		startShape:       cloneAny(startVal),
		current:          cloneAny(startVal),
		grabLocal:        grabLocal,
		overrideInfo:     info,
		overrideOld:      oldOv,
		overrideHadOld:   hadOld,
		overrideWasNil:   wasNilMap,
		overridePrevVer:  prevVer,
		overrideBaseComp: baseComp,
	}

	applyLive := func(val any) {
		e.writeShapeDragLive(obj, st, val)
		e.Rebuild()
	}

	if h.Kind == ShapeHandlePolygonMidpoint {
		switch s := startVal.(type) {
		case []sceneformat.Point:
			pts := slices.Clone(s)
			if len(pts) >= 2 && h.Index >= 0 && h.Index < len(pts) {
				a := pts[h.Index]
				b := pts[(h.Index+1)%len(pts)]
				mid := sceneformat.Point{
					X: e.SnapValue((a.X + b.X) / 2),
					Y: e.SnapValue((a.Y + b.Y) / 2),
				}
				insertAt := h.Index + 1
				pts = slices.Insert(pts, insertAt, mid)
				st.startShape = slices.Clone(pts)
				st.current = slices.Clone(pts)
				st.handle.Kind = ShapeHandlePolygonVertex
				st.handle.Index = insertAt
				st.grabLocal = math2d.Vec2{X: float32(mid.X), Y: float32(mid.Y)}
				st.inserted = true
				st.changed = true
				applyLive(st.current)
			}
		case [][2]float64:
			pts := slices.Clone(s)
			if len(pts) >= 2 && h.Index >= 0 && h.Index < len(pts) {
				a := pts[h.Index]
				b := pts[(h.Index+1)%len(pts)]
				mid := [2]float64{
					e.SnapValue((a[0] + b[0]) / 2),
					e.SnapValue((a[1] + b[1]) / 2),
				}
				insertAt := h.Index + 1
				pts = slices.Insert(pts, insertAt, mid)
				st.startShape = slices.Clone(pts)
				st.current = slices.Clone(pts)
				st.handle.Kind = ShapeHandlePolygonVertex
				st.handle.Index = insertAt
				st.grabLocal = math2d.Vec2{X: float32(mid[0]), Y: float32(mid[1])}
				st.inserted = true
				st.changed = true
				applyLive(st.current)
			}
		}
	} else if h.Kind == ShapeHandleBezierInsert {
		if pts, ok := startVal.([]sceneformat.PathPoint2D); ok {
			closed := e.isClosedBezierComponent(obj, h.Component)
			if nextPts, insertAt, subdivided := subdivideBezierPoints(pts, closed, h.Index, h.Param); subdivided {
				st.startShape = slices.Clone(nextPts)
				st.current = slices.Clone(nextPts)
				st.handle.Kind = ShapeHandleBezierAnchor
				st.handle.Index = insertAt
				st.handle.Param = 0
				st.grabLocal = math2d.Vec2{X: float32(nextPts[insertAt].X), Y: float32(nextPts[insertAt].Y)}
				st.inserted = true
				st.changed = true
				e.selectedBezierKnot = selectedBezierKnot{
					objectID:  h.ObjectID,
					component: h.Component,
					field:     h.Field,
					index:     insertAt,
				}
				applyLive(st.current)
			} else {
				return ShapeHandle2D{}, false
			}
		}
	} else if h.Kind == ShapeHandleBezierAnchor || h.Kind == ShapeHandleBezierIn || h.Kind == ShapeHandleBezierOut {
		e.selectedBezierKnot = selectedBezierKnot{
			objectID:  h.ObjectID,
			component: h.Component,
			field:     h.Field,
			index:     h.Index,
		}
	}

	e.shapeDrag = st
	e.Status = "Edit " + st.component + "." + st.field + " (" + st.handle.Kind.String() + ")"
	e.notify()
	return st.handle, true
}

func (e *Editor) writeShapeDragLive(obj *sceneformat.ObjectDoc, st shapeDragState, val any) {
	if st.overrideInfo.Origin != ObjectLocal {
		nextOv := cloneResolvedObjectOverride(st.overrideOld)
		nextMap := cloneMap(st.overrideBaseComp)
		if nextMap == nil {
			nextMap = make(map[string]any)
		}
		nextMap[st.field] = cloneAny(val)
		if nextOv.Components == nil {
			nextOv.Components = make(map[string]any)
		}
		nextOv.Components[st.component] = nextMap
		if e.Doc.Version < 2 {
			e.Doc.Version = 2
		}
		setOverrideOnDoc(e.Doc, st.overrideInfo, nextOv, !isEmptyObjectOverride(nextOv), st.overrideWasNil)
		return
	}
	if obj != nil {
		writeShapeFieldInPlace(obj, st.component, st.field, val)
	}
}

func (e *Editor) restoreShapeDragLive(st shapeDragState) bool {
	if st.overrideInfo.Origin != ObjectLocal {
		e.Doc.Version = st.overridePrevVer
		setOverrideOnDoc(e.Doc, st.overrideInfo, st.overrideOld, st.overrideHadOld, st.overrideWasNil)
		return true
	}
	if obj, _, _ := e.FindObject(st.objectID); obj != nil {
		restoreShapeFieldInPlace(obj, st)
		return true
	}
	return false
}

// UpdateShapeDrag2D updates the active shape handle drag to canvas point (x, y), applying snapping according to SnapSettings.
func (e *Editor) UpdateShapeDrag2D(x, y float32) {
	e.UpdateShapeDrag2DWith(x, y, false)
}

// UpdateShapeDrag2DWith updates the active shape handle drag to canvas point (x, y).
// When breakTangent is true (Alt-drag), dragging a Bézier tangent handle moves it independently without mirroring the opposite handle.
func (e *Editor) UpdateShapeDrag2DWith(x, y float32, breakTangent bool) {
	if e == nil || !e.shapeDrag.active || !isFiniteFloat32(x) || !isFiniteFloat32(y) {
		return
	}
	st := &e.shapeDrag
	obj, _ := e.FindResolvedObject(st.objectID)
	if obj == nil || e.playing {
		e.CancelShapeDrag2D()
		return
	}
	inv, ok := e.objectToLocalAffine(st.objectID, st.space, st.parallaxX, st.parallaxY)
	if !ok {
		return
	}
	cur := inv.TransformPoint(math2d.Vec2{X: x, Y: y})
	if !isFiniteVec(cur) {
		return
	}
	dx := float64(cur.X) - float64(st.grabLocal.X)
	dy := float64(cur.Y) - float64(st.grabLocal.Y)
	snapX := func(v float64) float64 { return e.SnapAxis2D(v, 0) }
	snapY := func(v float64) float64 { return e.SnapAxis2D(v, 1) }
	snap := e.SnapValue

	var next any
	switch st.handle.Kind {
	case ShapeHandlePoint:
		s := st.startShape.(sceneformat.Point)
		next = sceneformat.Point{
			X: snapX(s.X + dx),
			Y: snapY(s.Y + dy),
		}
	case ShapeHandleRectCenter:
		s := st.startShape.(sceneformat.Rect)
		next = sceneformat.Rect{
			X:      snapX(s.X + dx),
			Y:      snapY(s.Y + dy),
			Width:  s.Width,
			Height: s.Height,
		}
	case ShapeHandleRectN, ShapeHandleRectE, ShapeHandleRectS, ShapeHandleRectW,
		ShapeHandleRectNE, ShapeHandleRectSE, ShapeHandleRectSW, ShapeHandleRectNW:
		s := st.startShape.(sceneformat.Rect)
		x0, y0 := s.X, s.Y
		x1, y1 := s.X+s.Width, s.Y+s.Height
		nx0, ny0, nx1, ny1 := x0, y0, x1, y1
		switch st.handle.Kind {
		case ShapeHandleRectE:
			tx := snapX(x1 + dx)
			nx0, nx1 = min(x0, tx), max(x0, tx)
		case ShapeHandleRectW:
			tx := snapX(x0 + dx)
			nx0, nx1 = min(tx, x1), max(tx, x1)
		case ShapeHandleRectS:
			ty := snapY(y1 + dy)
			ny0, ny1 = min(y0, ty), max(y0, ty)
		case ShapeHandleRectN:
			ty := snapY(y0 + dy)
			ny0, ny1 = min(ty, y1), max(ty, y1)
		case ShapeHandleRectNE:
			tx, ty := snapX(x1+dx), snapY(y0+dy)
			nx0, nx1 = min(x0, tx), max(x0, tx)
			ny0, ny1 = min(ty, y1), max(ty, y1)
		case ShapeHandleRectSE:
			tx, ty := snapX(x1+dx), snapY(y1+dy)
			nx0, nx1 = min(x0, tx), max(x0, tx)
			ny0, ny1 = min(y0, ty), max(y0, ty)
		case ShapeHandleRectSW:
			tx, ty := snapX(x0+dx), snapY(y1+dy)
			nx0, nx1 = min(tx, x1), max(tx, x1)
			ny0, ny1 = min(y0, ty), max(y0, ty)
		case ShapeHandleRectNW:
			tx, ty := snapX(x0+dx), snapY(y0+dy)
			nx0, nx1 = min(tx, x1), max(tx, x1)
			ny0, ny1 = min(ty, y1), max(ty, y1)
		}
		next = sceneformat.Rect{
			X:      normZero(nx0),
			Y:      normZero(ny0),
			Width:  normZero(nx1 - nx0),
			Height: normZero(ny1 - ny0),
		}
	case ShapeHandleCircleCenter:
		s := st.startShape.(sceneformat.Circle)
		next = sceneformat.Circle{
			X:      snapX(s.X + dx),
			Y:      snapY(s.Y + dy),
			Radius: s.Radius,
		}
	case ShapeHandleCircleRadius:
		s := st.startShape.(sceneformat.Circle)
		grabDist := math.Hypot(float64(st.grabLocal.X)-s.X, float64(st.grabLocal.Y)-s.Y)
		curDist := math.Hypot(float64(cur.X)-s.X, float64(cur.Y)-s.Y)
		r := snap(max(0.0, s.Radius+(curDist-grabDist)))
		if r < 0 {
			r = 0
		}
		next = sceneformat.Circle{
			X:      s.X,
			Y:      s.Y,
			Radius: normZero(r),
		}
	case ShapeHandlePolygonVertex:
		switch s := st.startShape.(type) {
		case []sceneformat.Point:
			pts := slices.Clone(s)
			if st.handle.Index < 0 || st.handle.Index >= len(pts) {
				return
			}
			pts[st.handle.Index] = sceneformat.Point{
				X: snapX(pts[st.handle.Index].X + dx),
				Y: snapY(pts[st.handle.Index].Y + dy),
			}
			next = pts
		case [][2]float64:
			pts := slices.Clone(s)
			if st.handle.Index < 0 || st.handle.Index >= len(pts) {
				return
			}
			pts[st.handle.Index] = [2]float64{
				snapX(pts[st.handle.Index][0] + dx),
				snapY(pts[st.handle.Index][1] + dy),
			}
			next = pts
		default:
			return
		}
	case ShapeHandleBezierAnchor:
		s, ok := st.startShape.([]sceneformat.PathPoint2D)
		if !ok || st.handle.Index < 0 || st.handle.Index >= len(s) {
			return
		}
		pts := slices.Clone(s)
		pt := pts[st.handle.Index]
		pt.X = normZero(snapX(pt.X + dx))
		pt.Y = normZero(snapY(pt.Y + dy))
		pts[st.handle.Index] = pt
		next = pts
	case ShapeHandleBezierIn:
		s, ok := st.startShape.([]sceneformat.PathPoint2D)
		if !ok || st.handle.Index < 0 || st.handle.Index >= len(s) {
			return
		}
		pts := slices.Clone(s)
		pt := pts[st.handle.Index]
		hx := snapX(pt.X + pt.InX + dx)
		hy := snapY(pt.Y + pt.InY + dy)
		inX := normZero(hx - pt.X)
		inY := normZero(hy - pt.Y)
		pt.InX = inX
		pt.InY = inY
		if !breakTangent {
			pt.OutX = normZero(-inX)
			pt.OutY = normZero(-inY)
		}
		pts[st.handle.Index] = pt
		next = pts
	case ShapeHandleBezierOut:
		s, ok := st.startShape.([]sceneformat.PathPoint2D)
		if !ok || st.handle.Index < 0 || st.handle.Index >= len(s) {
			return
		}
		pts := slices.Clone(s)
		pt := pts[st.handle.Index]
		hx := snapX(pt.X + pt.OutX + dx)
		hy := snapY(pt.Y + pt.OutY + dy)
		outX := normZero(hx - pt.X)
		outY := normZero(hy - pt.Y)
		pt.OutX = outX
		pt.OutY = outY
		if !breakTangent {
			pt.InX = normZero(-outX)
			pt.InY = normZero(-outY)
		}
		pts[st.handle.Index] = pt
		next = pts
	default:
		return
	}

	st.current = next
	st.changed = true
	e.writeShapeDragLive(obj, *st, next)
	e.Rebuild()
	e.notify()
}

// EndShapeDrag2D finishes the active shape drag and commits it via SetComponentField as one undoable step.
// It returns true when a change was recorded.
func (e *Editor) EndShapeDrag2D() bool {
	if e == nil || !e.shapeDrag.active {
		return false
	}
	st := e.shapeDrag
	e.shapeDrag = shapeDragState{}
	if !e.restoreShapeDragLive(st) {
		e.notify()
		return false
	}
	if !st.changed {
		e.Rebuild()
		e.notify()
		return false
	}
	if st.overrideInfo.Origin != ObjectLocal {
		// Rebuild so SetComponentField sees the restored pre-drag resolved state when computing override diffs.
		e.Rebuild()
	}
	beforeLen := e.History.Len()
	if err := e.SetComponentField(st.objectID, st.component, st.field, st.current); err != nil {
		e.Rebuild()
		e.report(err)
		return false
	}
	return e.History.Len() > beforeLen
}

// CancelShapeDrag2D aborts any active shape handle drag, restoring the pre-drag component value and recording nothing.
func (e *Editor) CancelShapeDrag2D() bool {
	if e == nil || !e.shapeDrag.active {
		return false
	}
	st := e.shapeDrag
	e.shapeDrag = shapeDragState{}
	if e.restoreShapeDragLive(st) {
		e.Rebuild()
	}
	if st.inserted && st.handle.Kind == ShapeHandleBezierAnchor {
		e.selectedBezierKnot = selectedBezierKnot{}
	}
	e.Status = "Cancelled " + st.handle.Kind.String()
	e.notify()
	return true
}

// SelectedBezierPoint2D returns the currently selected FieldBezierPoints knot on the selected 2D object, if any.
func (e *Editor) SelectedBezierPoint2D() (objectID, component, field string, index int, ok bool) {
	if e == nil || !e.shapeHandlesEnabled() || e.SelectionCount() != 1 || e.selectedBezierKnot.objectID == "" || e.selectedBezierKnot.objectID != e.SelectedID {
		return "", "", "", -1, false
	}
	k := e.selectedBezierKnot
	obj, _ := e.FindResolvedObject(k.objectID)
	if obj == nil {
		return "", "", "", -1, false
	}
	ct, found := e.lookupComponentType(k.component)
	if !found {
		return "", "", "", -1, false
	}
	f, found := ct.Field(k.field)
	if !found || f.Kind != sceneformat.FieldBezierPoints {
		return "", "", "", -1, false
	}
	val, found := e.shapeFieldValue(obj, k.component, f)
	if !found {
		return "", "", "", -1, false
	}
	pts, isPts := val.([]sceneformat.PathPoint2D)
	if !isPts || k.index < 0 || k.index >= len(pts) {
		return "", "", "", -1, false
	}
	return k.objectID, k.component, k.field, k.index, true
}

func (e *Editor) hasSelectedBezierPoint2D() bool {
	_, _, _, _, ok := e.SelectedBezierPoint2D()
	return ok
}

// SelectBezierPoint2D selects knot index on objectID's FieldBezierPoints component field in 2D mode.
func (e *Editor) SelectBezierPoint2D(objectID, component, field string, index int) bool {
	if e == nil || !e.shapeHandlesEnabled() || objectID == "" || objectID != e.SelectedID || e.SelectionCount() != 1 {
		return false
	}
	obj, _ := e.FindResolvedObject(objectID)
	if obj == nil {
		return false
	}
	ct, ok := e.lookupComponentType(component)
	if !ok {
		return false
	}
	f, ok := ct.Field(field)
	if !ok || f.Kind != sceneformat.FieldBezierPoints {
		return false
	}
	val, ok := e.shapeFieldValue(obj, component, f)
	if !ok {
		return false
	}
	pts, ok := val.([]sceneformat.PathPoint2D)
	if !ok || index < 0 || index >= len(pts) {
		return false
	}
	e.selectedBezierKnot = selectedBezierKnot{
		objectID:  objectID,
		component: component,
		field:     field,
		index:     index,
	}
	e.notify()
	return true
}

// ClearBezierPointSelection2D clears any active Bézier knot selection without deselecting the object.
// Reports true only when a valid visible Bézier point selection was active.
func (e *Editor) ClearBezierPointSelection2D() bool {
	if e == nil {
		return false
	}
	wasValid := e.hasSelectedBezierPoint2D()
	if e.selectedBezierKnot.objectID != "" {
		e.selectedBezierKnot = selectedBezierKnot{}
		e.notify()
	}
	return wasValid
}

// InsertBezierPoint subdivides cubic Bézier segment segmentIndex at parameter t in (0, 1) using exact
// De Casteljau subdivision and commits the updated points list as one undoable SetComponentField step.
func (e *Editor) InsertBezierPoint(objectID, component, field string, segmentIndex int, t float64) error {
	if e == nil {
		return fmt.Errorf("editor: nil editor")
	}
	if e.playing {
		return ErrPlaying
	}
	if e.HistoryPreviewActive() {
		return ErrHistoryPreview
	}
	if e.viewportFrozen(objectID) {
		return fmt.Errorf("editor: object %q is locked or hidden", objectID)
	}
	if err := e.checkAgentTouchLock(objectID); err != nil {
		return err
	}
	if math.IsNaN(t) || math.IsInf(t, 0) || t <= 0 || t >= 1 {
		return fmt.Errorf("editor: bezier insert parameter %v must be in (0, 1)", t)
	}
	e.CancelShapeDrag2D()
	obj, _ := e.FindResolvedObject(objectID)
	if obj == nil {
		return fmt.Errorf("editor: object %q not found", objectID)
	}
	ct, ok := e.lookupComponentType(component)
	if !ok {
		return fmt.Errorf("editor: component %q is not registered", component)
	}
	f, ok := ct.Field(field)
	if !ok || f.Kind != sceneformat.FieldBezierPoints {
		return fmt.Errorf("editor: %s.%s is not a bezier points field", component, field)
	}
	cur, ok := e.shapeFieldValue(obj, component, f)
	if !ok {
		return fmt.Errorf("editor: object %q has no component %q", objectID, component)
	}
	pts := cur.([]sceneformat.PathPoint2D)
	if len(pts) >= sceneformat.MaxPath2DPoints {
		return fmt.Errorf("editor: bezier path already has maximum %d points", sceneformat.MaxPath2DPoints)
	}
	closed := e.isClosedBezierComponent(obj, component)
	nextPts, insertAt, subdivided := subdivideBezierPoints(pts, closed, segmentIndex, t)
	if !subdivided {
		return fmt.Errorf("editor: bezier segment index %d out of range", segmentIndex)
	}
	if err := e.SetComponentField(objectID, component, field, nextPts); err != nil {
		return err
	}
	if e.shapeHandlesEnabled() && e.SelectedID == objectID && e.SelectionCount() == 1 {
		e.selectedBezierKnot = selectedBezierKnot{
			objectID:  objectID,
			component: component,
			field:     field,
			index:     insertAt,
		}
		e.notify()
	}
	return nil
}

// RemoveBezierPoint removes control point index from a FieldBezierPoints component field as one undoable
// SetComponentField step, refusing removals that would leave fewer than 2 control points.
func (e *Editor) RemoveBezierPoint(objectID, component, field string, index int) error {
	if e == nil {
		return fmt.Errorf("editor: nil editor")
	}
	if e.playing {
		return ErrPlaying
	}
	if e.HistoryPreviewActive() {
		return ErrHistoryPreview
	}
	if e.viewportFrozen(objectID) {
		return fmt.Errorf("editor: object %q is locked or hidden", objectID)
	}
	if err := e.checkAgentTouchLock(objectID); err != nil {
		return err
	}
	e.CancelShapeDrag2D()
	obj, _ := e.FindResolvedObject(objectID)
	if obj == nil {
		return fmt.Errorf("editor: object %q not found", objectID)
	}
	ct, ok := e.lookupComponentType(component)
	if !ok {
		return fmt.Errorf("editor: component %q is not registered", component)
	}
	f, ok := ct.Field(field)
	if !ok || f.Kind != sceneformat.FieldBezierPoints {
		return fmt.Errorf("editor: %s.%s is not a bezier points field", component, field)
	}
	cur, ok := e.shapeFieldValue(obj, component, f)
	if !ok {
		return fmt.Errorf("editor: object %q has no component %q", objectID, component)
	}
	pts := slices.Clone(cur.([]sceneformat.PathPoint2D))
	if index < 0 || index >= len(pts) {
		return fmt.Errorf("editor: bezier point index %d out of range [0, %d)", index, len(pts))
	}
	if len(pts) <= minBezierPoints {
		return fmt.Errorf("editor: bezier path must keep at least %d points", minBezierPoints)
	}
	pts = slices.Delete(pts, index, index+1)
	if err := e.SetComponentField(objectID, component, field, pts); err != nil {
		return err
	}
	if e.selectedBezierKnot.objectID == objectID && e.selectedBezierKnot.component == component && e.selectedBezierKnot.field == field {
		switch {
		case index < e.selectedBezierKnot.index:
			e.selectedBezierKnot.index--
		case index == e.selectedBezierKnot.index && e.selectedBezierKnot.index >= len(pts):
			e.selectedBezierKnot.index = len(pts) - 1
		}
		if e.selectedBezierKnot.index < 0 || e.selectedBezierKnot.index >= len(pts) {
			e.selectedBezierKnot = selectedBezierKnot{}
		}
		e.notify()
	}
	return nil
}

// DeleteSelectedBezierPoint2D removes the currently selected Bézier anchor knot on the selected 2D object.
func (e *Editor) DeleteSelectedBezierPoint2D() error {
	objID, comp, field, idx, ok := e.SelectedBezierPoint2D()
	if !ok {
		return fmt.Errorf("editor: no bezier point selected")
	}
	return e.RemoveBezierPoint(objID, comp, field, idx)
}

func (e *Editor) selectedBezierClosedComponent() (objectID, compName string, closed bool, ok bool) {
	if e == nil || e.ViewMode != ViewMode2D || e.SelectionCount() != 1 || e.SelectedID == "" || e.viewportFrozen(e.SelectedID) {
		return "", "", false, false
	}
	obj, _ := e.FindResolvedObject(e.SelectedID)
	if obj == nil || len(obj.Components) == 0 {
		return "", "", false, false
	}
	// Prefer the selected knot's component if it declares a "closed" bool field, else the built-in "path2d", else the first matching component.
	candidates := sortedMapKeys(obj.Components)
	if e.selectedBezierKnot.objectID == e.SelectedID && e.selectedBezierKnot.component != "" {
		candidates = append([]string{e.selectedBezierKnot.component}, candidates...)
	} else if _, has := obj.Components[sceneformat.Path2DComponentName]; has {
		candidates = append([]string{sceneformat.Path2DComponentName}, candidates...)
	}
	for _, comp := range candidates {
		if _, exists := obj.Components[comp]; !exists {
			continue
		}
		ct, found := e.lookupComponentType(comp)
		if !found {
			continue
		}
		hasBezier := false
		hasClosed := false
		for _, f := range ct.Fields {
			if f.Kind == sceneformat.FieldBezierPoints {
				hasBezier = true
			}
			if f.Name == "closed" && f.Kind == sceneformat.FieldBool {
				hasClosed = true
			}
		}
		if hasBezier && hasClosed {
			return e.SelectedID, comp, e.isClosedBezierComponent(obj, comp), true
		}
	}
	return "", "", false, false
}

// SetPath2DClosed sets the "closed" loop field on objectID's Bézier path component (such as "path2d") as one undoable step.
func (e *Editor) SetPath2DClosed(objectID, component string, closed bool) error {
	if e == nil {
		return fmt.Errorf("editor: nil editor")
	}
	if e.playing {
		return ErrPlaying
	}
	if e.HistoryPreviewActive() {
		return ErrHistoryPreview
	}
	if e.viewportFrozen(objectID) {
		return fmt.Errorf("editor: object %q is locked or hidden", objectID)
	}
	if err := e.checkAgentTouchLock(objectID); err != nil {
		return err
	}
	e.CancelShapeDrag2D()
	obj, _ := e.FindResolvedObject(objectID)
	if obj == nil {
		return fmt.Errorf("editor: object %q not found", objectID)
	}
	if _, exists := obj.Components[component]; !exists {
		return fmt.Errorf("editor: object %q has no component %q", objectID, component)
	}
	ct, ok := e.lookupComponentType(component)
	if !ok {
		return fmt.Errorf("editor: component %q is not registered", component)
	}
	cf, ok := ct.Field("closed")
	if !ok || cf.Kind != sceneformat.FieldBool {
		return fmt.Errorf("editor: component %q has no boolean closed field", component)
	}
	return e.SetComponentField(objectID, component, "closed", closed)
}

// TogglePath2DClosed toggles the "closed" loop flag on objectID's Bézier path component (defaulting to "path2d" when component is empty) as one undoable step.
func (e *Editor) TogglePath2DClosed(objectID, component string) error {
	if e == nil {
		return fmt.Errorf("editor: nil editor")
	}
	if component == "" {
		component = sceneformat.Path2DComponentName
	}
	obj, _ := e.FindResolvedObject(objectID)
	if obj == nil {
		return fmt.Errorf("editor: object %q not found", objectID)
	}
	return e.SetPath2DClosed(objectID, component, !e.isClosedBezierComponent(obj, component))
}

// AddPolygonVertex inserts pt into the FieldPolygon component field after afterIndex (or appends when afterIndex < 0 or >= len(poly)) as one undoable SetComponentField step.
func (e *Editor) AddPolygonVertex(objectID, component, field string, afterIndex int, pt sceneformat.Point) error {
	if e.playing {
		return ErrPlaying
	}
	e.CancelShapeDrag2D()
	obj, _, _ := e.FindObject(objectID)
	if obj == nil {
		return fmt.Errorf("editor: object %q not found", objectID)
	}
	ct, ok := e.lookupComponentType(component)
	if !ok {
		return fmt.Errorf("editor: component %q is not registered", component)
	}
	f, ok := ct.Field(field)
	if !ok || (f.Kind != sceneformat.FieldPolygon && !isEditablePointListField(component, f)) {
		return fmt.Errorf("editor: %s.%s is not a polygon field", component, field)
	}
	cur, ok := e.shapeFieldValue(obj, component, f)
	if !ok {
		return fmt.Errorf("editor: object %q has no component %q", objectID, component)
	}
	pt, err := sceneformat.ParsePoint(pt)
	if err != nil {
		return err
	}
	if f.Kind == sceneformat.FieldPointList {
		pts := slices.Clone(cur.([][2]float64))
		pair := [2]float64{pt.X, pt.Y}
		if afterIndex < 0 || afterIndex >= len(pts) {
			pts = append(pts, pair)
		} else {
			pts = slices.Insert(pts, afterIndex+1, pair)
		}
		return e.SetComponentField(objectID, component, field, pts)
	}
	pts := slices.Clone(cur.([]sceneformat.Point))
	if afterIndex < 0 || afterIndex >= len(pts) {
		pts = append(pts, pt)
	} else {
		pts = slices.Insert(pts, afterIndex+1, pt)
	}
	return e.SetComponentField(objectID, component, field, pts)
}

// RemovePolygonVertex removes the vertex at index from a FieldPolygon (or editable FieldPointList) component field as one undoable SetComponentField step.
// Removing a vertex that would leave fewer than the minimum vertex count (2 for open line2d, 3 for polygons) is refused.
func (e *Editor) RemovePolygonVertex(objectID, component, field string, index int) error {
	if e.playing {
		return ErrPlaying
	}
	e.CancelShapeDrag2D()
	obj, _, _ := e.FindObject(objectID)
	if obj == nil {
		return fmt.Errorf("editor: object %q not found", objectID)
	}
	ct, ok := e.lookupComponentType(component)
	if !ok {
		return fmt.Errorf("editor: component %q is not registered", component)
	}
	f, ok := ct.Field(field)
	if !ok || (f.Kind != sceneformat.FieldPolygon && !isEditablePointListField(component, f)) {
		return fmt.Errorf("editor: %s.%s is not a polygon field", component, field)
	}
	cur, ok := e.shapeFieldValue(obj, component, f)
	if !ok {
		return fmt.Errorf("editor: object %q has no component %q", objectID, component)
	}
	if f.Kind == sceneformat.FieldPointList {
		pts := slices.Clone(cur.([][2]float64))
		if index < 0 || index >= len(pts) {
			return fmt.Errorf("editor: polygon vertex index %d out of range [0, %d)", index, len(pts))
		}
		minVerts := minPolygonVerts
		if isOpenPointListComponent(obj, component) {
			minVerts = 2
		}
		if len(pts) <= minVerts {
			return fmt.Errorf("editor: %s must keep at least %d vertices", component, minVerts)
		}
		pts = slices.Delete(pts, index, index+1)
		return e.SetComponentField(objectID, component, field, pts)
	}
	pts := slices.Clone(cur.([]sceneformat.Point))
	if index < 0 || index >= len(pts) {
		return fmt.Errorf("editor: polygon vertex index %d out of range [0, %d)", index, len(pts))
	}
	if len(pts) <= minPolygonVerts {
		return fmt.Errorf("editor: polygon must keep at least %d vertices", minPolygonVerts)
	}
	pts = slices.Delete(pts, index, index+1)
	return e.SetComponentField(objectID, component, field, pts)
}

// HandleCanvasSecondaryPress handles a secondary (right-button) press at canvas coordinates (x, y) in 2D edit mode.
// When the press hits a polygon vertex handle on the selected object with the Select or Move tool, it removes that vertex as one undoable step and reports true.
// Otherwise, when the press hits a 2D viewport guide line, it removes that guide line and reports true.
func (e *Editor) HandleCanvasSecondaryPress(x, y float32) bool {
	if e == nil || e.playing || e.HistoryPreviewActive() || e.ViewMode != ViewMode2D {
		return false
	}
	if e.shapeHandlesEnabled() && e.handleShapePress2D(x, y, true) {
		return true
	}
	if axis, idx := e.PickGuide2D(x, y); axis != GuideAxisNone {
		return e.RemoveGuide2D(axis, idx)
	}
	return false
}

func (e *Editor) handleShapePress2D(x, y float32, removeVertex bool) bool {
	if !e.shapeHandlesEnabled() {
		return false
	}
	h, ok := e.PickShapeHandle2D(x, y)
	if !ok {
		return false
	}
	if removeVertex {
		if h.Kind == ShapeHandlePolygonVertex {
			e.report(e.RemovePolygonVertex(h.ObjectID, h.Component, h.Field, h.Index))
			return true
		}
		if h.Kind == ShapeHandleBezierAnchor {
			e.report(e.RemoveBezierPoint(h.ObjectID, h.Component, h.Field, h.Index))
			return true
		}
		return false
	}
	if h.Kind == ShapeHandleBezierInsert {
		e.report(e.InsertBezierPoint(h.ObjectID, h.Component, h.Field, h.Index, h.Param))
		return true
	}
	if h.Kind == ShapeHandleBezierAnchor || h.Kind == ShapeHandleBezierIn || h.Kind == ShapeHandleBezierOut {
		e.SelectBezierPoint2D(h.ObjectID, h.Component, h.Field, h.Index)
		return true
	}
	if h.Kind == ShapeHandlePolygonMidpoint {
		obj, _ := e.FindResolvedObject(h.ObjectID)
		ct, ok := e.lookupComponentType(h.Component)
		if obj == nil || !ok {
			return false
		}
		f, ok := ct.Field(h.Field)
		if !ok {
			return false
		}
		cur, ok := e.shapeFieldValue(obj, h.Component, f)
		if !ok {
			return false
		}
		var mid sceneformat.Point
		switch pts := cur.(type) {
		case []sceneformat.Point:
			if h.Index < 0 || h.Index >= len(pts) {
				return false
			}
			a := pts[h.Index]
			b := pts[(h.Index+1)%len(pts)]
			mid = sceneformat.Point{
				X: e.SnapValue((a.X + b.X) / 2),
				Y: e.SnapValue((a.Y + b.Y) / 2),
			}
		case [][2]float64:
			if h.Index < 0 || h.Index >= len(pts) {
				return false
			}
			a := pts[h.Index]
			b := pts[(h.Index+1)%len(pts)]
			mid = sceneformat.Point{
				X: e.SnapValue((a[0] + b[0]) / 2),
				Y: e.SnapValue((a[1] + b[1]) / 2),
			}
		default:
			return false
		}
		e.report(e.AddPolygonVertex(h.ObjectID, h.Component, h.Field, h.Index, mid))
		return true
	}
	// Clicking on a shape handle of the selected object with Select keeps the selection instead of deselecting when the shape extends outside the sprite bounds.
	return e.Tool == ToolSelect
}

func writeShapeFieldInPlace(obj *sceneformat.ObjectDoc, comp, field string, val any) {
	if obj.Components == nil {
		obj.Components = make(map[string]any)
	}
	m, ok := obj.Components[comp].(map[string]any)
	if !ok || m == nil {
		m = make(map[string]any)
		obj.Components[comp] = m
	}
	m[field] = cloneAny(val)
}

func restoreShapeFieldInPlace(obj *sceneformat.ObjectDoc, st shapeDragState) {
	if !st.compExisted {
		delete(obj.Components, st.component)
		if !st.hadComps && len(obj.Components) == 0 {
			obj.Components = nil
		}
		return
	}
	m, ok := obj.Components[st.component].(map[string]any)
	if !ok || m == nil {
		return
	}
	if !st.fieldExisted {
		delete(m, st.field)
		return
	}
	m[st.field] = cloneAny(st.origVal)
}

func normZero(v float64) float64 {
	if v == 0 {
		return 0
	}
	return v
}

// --- 2D Viewport Drawing ---

func shapeBaseColor(p theme.Palette, compName string) core.Color {
	lc := strings.ToLower(compName)
	switch {
	case strings.Contains(lc, "trigger"), strings.Contains(lc, "sensor"), strings.Contains(lc, "area"):
		return p.Warning.Fg
	case strings.Contains(lc, "nav"), strings.Contains(lc, "path"), strings.Contains(lc, "spawn"):
		return p.Added.Fg
	case strings.Contains(lc, "light"), strings.Contains(lc, "occlud"), strings.Contains(lc, "shadow"):
		return p.Agent.Fg
	default:
		return p.Accent.Fg
	}
}

func fillAndStrokePolygon(d *core.Drawing, pts []math2d.Vec2, fill, stroke core.Color) {
	if len(pts) == 0 {
		return
	}
	d.BeginPath().MoveTo(pts[0].X, pts[0].Y)
	for _, p := range pts[1:] {
		d.LineTo(p.X, p.Y)
	}
	if len(pts) >= 3 {
		d.ClosePath()
		d.SetFillColor(fill).Fill()
		d.BeginPath().MoveTo(pts[0].X, pts[0].Y)
		for _, p := range pts[1:] {
			d.LineTo(p.X, p.Y)
		}
		d.ClosePath()
	}
	d.SetStrokeColor(stroke).Stroke()
}

func (e *Editor) drawComponentShapes2D(d *core.Drawing, scene *sceneformat.BuiltScene) {
	if e.drawOverlayOverride != nil {
		return
	}
	shapes := e.VisibleShapes2D()
	if len(shapes) == 0 {
		return
	}
	showCollision := e.overlayActive(OverlayCollisionShapes)
	showTriggers := e.overlayActive(OverlayTriggers)
	showPatrol := e.overlayActive(OverlayPatrolPaths)
	saved := false
	for _, s := range shapes {
		// Component shape fields are rendered by the Collision shapes, Triggers, and Patrol
		// paths viewport overlays (covering both unselected and selected objects). Skip them
		// here when their overlay is active to avoid double-drawing, and skip non-selected
		// ShowAllShapes entries when their overlay is off so toggling the overlay off hides them
		// in the live viewport just as viewport_image does.
		var overlayOn bool
		switch {
		case isPatrolComponentName(s.Component):
			overlayOn = showPatrol
		case isTriggerComponentName(s.Component):
			overlayOn = showTriggers
		default:
			overlayOn = showCollision
		}
		if (s.Kind.IsShape() && overlayOn) || (!s.Selected && (s.Kind != sceneformat.FieldBezierPoints || !e.ShowAllShapes)) {
			continue
		}
		if !saved {
			d.Save()
			saved = true
		}
		base := shapeBaseColor(e.activePalette(), s.Component)
		strokeAlpha := float32(0.55)
		fillAlpha := float32(0.07)
		lineW := float32(1.25)
		if s.Selected {
			strokeAlpha = 0.95
			fillAlpha = 0.15
			lineW = 1.75
		}
		stroke := ui.Alpha(base, strokeAlpha)
		fill := ui.Alpha(base, fillAlpha)
		d.SetLineWidth(lineW)
		switch s.Kind {
		case sceneformat.FieldPoint:
			if len(s.Points) == 1 {
				p := s.Points[0]
				const arm float32 = 8
				d.SetStrokeColor(stroke)
				d.BeginPath().MoveTo(p.X-arm, p.Y).LineTo(p.X+arm, p.Y).MoveTo(p.X, p.Y-arm).LineTo(p.X, p.Y+arm).Stroke()
				d.SetFillColor(fill)
				d.BeginPath().Ellipse(p.X, p.Y, 4, 4).Fill().Stroke()
			}
		case sceneformat.FieldRect, sceneformat.FieldCircle, sceneformat.FieldPolygon, sceneformat.FieldPointList:
			if len(s.Points) == 1 {
				p := s.Points[0]
				d.SetFillColor(stroke)
				d.BeginPath().Ellipse(p.X, p.Y, 3, 3).Fill()
			} else if len(s.Points) >= 2 {
				if s.Kind == sceneformat.FieldPointList && s.Component == sceneformat.Line2DComponentName {
					d.BeginPath().MoveTo(s.Points[0].X, s.Points[0].Y)
					for _, p := range s.Points[1:] {
						d.LineTo(p.X, p.Y)
					}
					if obj, _ := e.FindResolvedObject(s.ObjectID); !isOpenPointListComponent(obj, s.Component) {
						d.ClosePath()
					}
					d.SetStrokeColor(stroke).Stroke()
				} else {
					fillAndStrokePolygon(d, s.Points, fill, stroke)
				}
			}
		case sceneformat.FieldBezierPoints:
			if len(s.Points) == 1 {
				p := s.Points[0]
				d.SetFillColor(stroke)
				d.BeginPath().Ellipse(p.X, p.Y, 3, 3).Fill()
			} else if len(s.Points) >= 2 {
				d.BeginPath().MoveTo(s.Points[0].X, s.Points[0].Y)
				for _, p := range s.Points[1:] {
					d.LineTo(p.X, p.Y)
				}
				d.SetStrokeColor(stroke).Stroke()
			}
		}
	}
	if saved {
		d.Restore()
	}
}

func (e *Editor) drawComponentShapeHandles2D(d *core.Drawing) {
	handles := e.ShapeHandles2D()
	if len(handles) == 0 {
		return
	}
	active, hasActive := e.ActiveShapeHandle2D()
	selObj, selComp, selField, selIdx, hasSelKnot := e.SelectedBezierPoint2D()
	d.Save()
	spec := e.activePalette()

	// Draw Bézier tangent lines first so anchor diamonds and tangent circles sit cleanly on top.
	type knotKey struct {
		obj, comp, field string
		idx              int
	}
	anchorPos := make(map[knotKey]math2d.Vec2)
	for _, h := range handles {
		if h.Kind == ShapeHandleBezierAnchor {
			anchorPos[knotKey{h.ObjectID, h.Component, h.Field, h.Index}] = h.Pos
		}
	}
	if len(anchorPos) > 0 {
		d.SetLineWidth(1)
		for _, h := range handles {
			if h.Kind != ShapeHandleBezierIn && h.Kind != ShapeHandleBezierOut {
				continue
			}
			aPos, ok := anchorPos[knotKey{h.ObjectID, h.Component, h.Field, h.Index}]
			if !ok {
				continue
			}
			stroke := ui.Alpha(shapeBaseColor(spec, h.Component), 0.7)
			d.SetStrokeColor(stroke)
			d.BeginPath().MoveTo(aPos.X, aPos.Y).LineTo(h.Pos.X, h.Pos.Y).Stroke()
		}
	}

	d.SetLineWidth(1.5)
	for _, h := range handles {
		isActive := hasActive &&
			h.ObjectID == active.ObjectID &&
			h.Component == active.Component &&
			h.Field == active.Field &&
			h.Kind == active.Kind &&
			h.Index == active.Index
		isSelectedKnot := hasSelKnot &&
			h.Kind == ShapeHandleBezierAnchor &&
			h.ObjectID == selObj &&
			h.Component == selComp &&
			h.Field == selField &&
			h.Index == selIdx
		stroke := shapeBaseColor(spec, h.Component)
		fill := spec.TextPrimary
		if isActive || isSelectedKnot {
			fill = spec.Warning.Fg
			stroke = spec.Bg
		}
		p := h.Pos
		switch h.Kind {
		case ShapeHandlePolygonMidpoint:
			d.SetFillColor(ui.Alpha(spec.Bg, 0.75))
			d.SetStrokeColor(stroke)
			d.BeginPath().Ellipse(p.X, p.Y, shapeMidHalf, shapeMidHalf).Fill().Stroke()
		case ShapeHandleBezierInsert:
			r := shapeMidHalf - 1
			d.SetFillColor(ui.Alpha(spec.Bg, 0.75))
			d.SetStrokeColor(ui.Alpha(stroke, 0.7))
			d.BeginPath().Ellipse(p.X, p.Y, r, r).Fill().Stroke()
		case ShapeHandleBezierIn, ShapeHandleBezierOut:
			d.SetFillColor(fill)
			d.SetStrokeColor(stroke)
			d.BeginPath().Ellipse(p.X, p.Y, shapeMidHalf, shapeMidHalf).Fill().Stroke()
		case ShapeHandleBezierAnchor:
			r := shapeHandleHalf
			d.SetFillColor(fill)
			d.SetStrokeColor(stroke)
			d.BeginPath().
				MoveTo(p.X, p.Y-r).
				LineTo(p.X+r, p.Y).
				LineTo(p.X, p.Y+r).
				LineTo(p.X-r, p.Y).
				ClosePath().
				Fill().Stroke()
		case ShapeHandlePolygonVertex, ShapeHandlePoint, ShapeHandleCircleRadius, ShapeHandleCircleCenter:
			d.SetFillColor(fill)
			d.SetStrokeColor(stroke)
			d.BeginPath().Ellipse(p.X, p.Y, shapeHandleHalf, shapeHandleHalf).Fill().Stroke()
		default:
			d.SetFillColor(fill)
			d.SetStrokeColor(stroke)
			d.FillRect(p.X-shapeHandleHalf, p.Y-shapeHandleHalf, 2*shapeHandleHalf, 2*shapeHandleHalf)
			d.StrokeRect(p.X-shapeHandleHalf, p.Y-shapeHandleHalf, 2*shapeHandleHalf, 2*shapeHandleHalf)
		}
	}
	d.Restore()
}
