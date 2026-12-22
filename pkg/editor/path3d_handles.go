package editor

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

const (
	path3DSegmentSteps           = 24
	path3DPickSamples            = 32
	path3DCurvePickRadius        = float32(11)
	minPath3DPoints              = 2
	path3DTiltTickStride         = 6
	path3DTiltTickScale          = 0.24
	path3DKnotDiamondRadius      = float32(5.5)
	path3DKnotActiveRadius       = float32(7)
	path3DTangentKnobRadius      = float32(4.2)
	path3DTangentActiveRadius    = float32(5.8)
	path3DInsertMidRadius        = float32(3.0)
	path3DScreenRefineIterations = 16
)

// Path3DHandle identifies one interactive 3D viewport handle on the selected Path3D object.
type Path3DHandle struct {
	ObjectID string
	Kind     Handle3DKind
	// Index is the knot index for Handle3DPathKnot/In/Out, or the segment index for Handle3DPathInsert.
	Index int
	// Param is the cubic Bézier segment parameter in (0, 1) for Handle3DPathInsert.
	Param float64
	// WorldPos is the handle's position in world space.
	WorldPos [3]float32
}

// Path3DCurveSample3D is one tessellated sample along a Path3D cubic Bézier curve in world space.
type Path3DCurveSample3D struct {
	Pos     [3]float32
	Tangent [3]float32
	Up      [3]float32
	Segment int
	Param   float64
}

type selectedPath3DKnot struct {
	objectID string
	index    int
}

func isPath3DHandleKind(kind Handle3DKind) bool {
	switch kind {
	case Handle3DPathKnot, Handle3DPathIn, Handle3DPathOut, Handle3DPathInsert:
		return true
	default:
		return false
	}
}

func clonePath3DDoc(p *sceneformat.Path3DDoc) *sceneformat.Path3DDoc {
	if p == nil {
		return nil
	}
	cp := *p
	cp.Points = slices.Clone(p.Points)
	return &cp
}

func normZero32(v float32) float32 {
	if v == 0 {
		return 0
	}
	return v
}

func isFinitePath3DPoint(pt sceneformat.Path3DPoint) bool {
	for _, v := range pt.P {
		if !isFiniteFloat32(v) {
			return false
		}
	}
	for _, v := range pt.In {
		if !isFiniteFloat32(v) {
			return false
		}
	}
	for _, v := range pt.Out {
		if !isFiniteFloat32(v) {
			return false
		}
	}
	return isFiniteFloat32(pt.Tilt)
}

func normalizePath3DPoint(pt sceneformat.Path3DPoint) sceneformat.Path3DPoint {
	for i := range 3 {
		pt.P[i] = normZero32(pt.P[i])
		pt.In[i] = normZero32(pt.In[i])
		pt.Out[i] = normZero32(pt.Out[i])
	}
	pt.Tilt = normZero32(pt.Tilt)
	return pt
}

func validatePath3DDoc(doc *sceneformat.Path3DDoc) error {
	if doc == nil {
		return errors.New("editor: nil path3d")
	}
	if len(doc.Points) < minPath3DPoints {
		return fmt.Errorf("editor: path3d requires at least %d points", minPath3DPoints)
	}
	for i, pt := range doc.Points {
		if !isFinitePath3DPoint(pt) {
			return fmt.Errorf("editor: path3d point %d has non-finite values", i)
		}
	}
	return nil
}

func path3DSegmentCount(n int, closed bool) int {
	if n < 2 {
		return 0
	}
	if closed {
		return n
	}
	return n - 1
}

func path3DSegmentLocalControlPoints(pts []sceneformat.Path3DPoint, seg int) (p0, p1, p2, p3 [3]float64) {
	a := pts[seg]
	b := pts[(seg+1)%len(pts)]
	p0 = vec64(a.P)
	p1 = add64(p0, vec64(a.Out))
	p3 = vec64(b.P)
	p2 = add64(p3, vec64(b.In))
	return p0, p1, p2, p3
}

func evalCubicBezier3D64(p0, p1, p2, p3 [3]float64, t float64) [3]float64 {
	u := 1 - t
	uu := u * u
	tt := t * t
	uuu := uu * u
	ttt := tt * t
	c1 := 3 * uu * t
	c2 := 3 * u * tt
	return [3]float64{
		uuu*p0[0] + c1*p1[0] + c2*p2[0] + ttt*p3[0],
		uuu*p0[1] + c1*p1[1] + c2*p2[1] + ttt*p3[1],
		uuu*p0[2] + c1*p1[2] + c2*p2[2] + ttt*p3[2],
	}
}

func evalCubicBezier3DDeriv64(p0, p1, p2, p3 [3]float64, t float64) [3]float64 {
	u := 1 - t
	d0 := scale64(sub64(p1, p0), 3*u*u)
	d1 := scale64(sub64(p2, p1), 6*u*t)
	d2 := scale64(sub64(p3, p2), 3*t*t)
	deriv := add64(add64(d0, d1), d2)
	if len64(deriv) > 1e-8 {
		return deriv
	}
	// Degenerate zero-handle endpoint fallback: step slightly inward or use chord direction.
	if t < 0.5 {
		alt := sub64(evalCubicBezier3D64(p0, p1, p2, p3, math.Min(1, t+1e-3)), evalCubicBezier3D64(p0, p1, p2, p3, t))
		if len64(alt) > 1e-8 {
			return alt
		}
	} else {
		alt := sub64(evalCubicBezier3D64(p0, p1, p2, p3, t), evalCubicBezier3D64(p0, p1, p2, p3, math.Max(0, t-1e-3)))
		if len64(alt) > 1e-8 {
			return alt
		}
	}
	return sub64(p3, p0)
}

// rotateAroundUnitAxis64 rotates v around unit axis k by angle rad using Rodrigues' formula.
func rotateAroundUnitAxis64(v, k [3]float64, rad float64) [3]float64 {
	cs := math.Cos(rad)
	sn := math.Sin(rad)
	kCrossV := cross64(k, v)
	kDotV := dot64(k, v)
	return add64(
		add64(scale64(v, cs), scale64(kCrossV, sn)),
		scale64(k, kDotV*(1-cs)),
	)
}

// parallelTransportUp64 transports an orthonormal up vector from unit tangent tPrev to unit tangent tCur.
func parallelTransportUp64(up, tPrev, tCur [3]float64) [3]float64 {
	axis := cross64(tPrev, tCur)
	axisLen := len64(axis)
	nextUp := up
	if axisLen > 1e-7 {
		unitAxis := scale64(axis, 1/axisLen)
		angle := math.Atan2(axisLen, clamp64(dot64(tPrev, tCur), -1, 1))
		nextUp = rotateAroundUnitAxis64(up, unitAxis, angle)
	}
	// Gram-Schmidt re-orthogonalization against tCur.
	nextUp = sub64(nextUp, scale64(tCur, dot64(nextUp, tCur)))
	if len64(nextUp) < 1e-7 {
		return initialFrameUp64(tCur)
	}
	return normalize64(nextUp)
}

func initialFrameUp64(tangent [3]float64) [3]float64 {
	ref := [3]float64{0, 1, 0}
	if math.Abs(dot64(tangent, ref)) > 0.99 {
		ref = [3]float64{0, 0, 1}
	}
	u := sub64(ref, scale64(tangent, dot64(ref, tangent)))
	if len64(u) < 1e-7 {
		return [3]float64{0, 1, 0}
	}
	return normalize64(u)
}

// tessellatePath3DWorld evaluates doc's cubic Bézier segments in world space with a smooth
// parallel-transport frame rolled by each segment's interpolated Tilt (degrees).
func tessellatePath3DWorld(doc *sceneformat.Path3DDoc, world aff3, stepsPerSeg int) []Path3DCurveSample3D {
	if doc == nil || len(doc.Points) < 2 {
		return nil
	}
	if stepsPerSeg <= 0 {
		stepsPerSeg = path3DSegmentSteps
	}
	pts := doc.Points
	n := len(pts)
	segs := path3DSegmentCount(n, doc.Closed)
	out := make([]Path3DCurveSample3D, 0, segs*stepsPerSeg+1)

	var baseUp [3]float64
	var prevT [3]float64
	hasFrame := false

	for seg := range segs {
		lp0, lp1, lp2, lp3 := path3DSegmentLocalControlPoints(pts, seg)
		w0 := world.point(lp0)
		w1 := world.point(lp1)
		w2 := world.point(lp2)
		w3 := world.point(lp3)
		if !isFinite3F64(w0) || !isFinite3F64(w1) || !isFinite3F64(w2) || !isFinite3F64(w3) {
			continue
		}
		tiltA := float64(pts[seg].Tilt)
		tiltB := float64(pts[(seg+1)%n].Tilt)

		startK := 0
		if len(out) > 0 {
			startK = 1
		}
		for k := startK; k <= stepsPerSeg; k++ {
			t := float64(k) / float64(stepsPerSeg)
			pos := evalCubicBezier3D64(w0, w1, w2, w3, t)
			rawT := evalCubicBezier3DDeriv64(w0, w1, w2, w3, t)
			var tan, tiltedUp [3]float64
			if isFinite3F64(rawT) && len64(rawT) > 1e-8 {
				tan = normalize64(rawT)
				if !hasFrame {
					baseUp = initialFrameUp64(tan)
					hasFrame = true
				} else {
					baseUp = parallelTransportUp64(baseUp, prevT, tan)
				}
				prevT = tan
				tiltDeg := tiltA + (tiltB-tiltA)*t
				if !math.IsNaN(tiltDeg) && !math.IsInf(tiltDeg, 0) && tiltDeg != 0 {
					tiltedUp = normalize64(rotateAroundUnitAxis64(baseUp, tan, tiltDeg*(math.Pi/180)))
				} else {
					tiltedUp = baseUp
				}
			}
			out = append(out, Path3DCurveSample3D{
				Pos:     vec32(pos),
				Tangent: vec32(tan),
				Up:      vec32(tiltedUp),
				Segment: seg,
				Param:   t,
			})
		}
	}
	return out
}

// subdividePath3DPoints splits segment seg of pts at parameter t in (0, 1) using exact 3D De Casteljau
// subdivision, updating neighboring Out/In tangents and linearly interpolating Tilt so the curve
// geometry is mathematically identical before and after insertion.
func subdividePath3DPoints(pts []sceneformat.Path3DPoint, closed bool, seg int, t float64) ([]sceneformat.Path3DPoint, int, bool) {
	segs := path3DSegmentCount(len(pts), closed)
	if seg < 0 || seg >= segs || math.IsNaN(t) || math.IsInf(t, 0) || t <= 0 || t >= 1 {
		return nil, -1, false
	}
	p0, p1, p2, p3 := path3DSegmentLocalControlPoints(pts, seg)
	q0 := lerp64(p0, p1, t)
	q1 := lerp64(p1, p2, t)
	q2 := lerp64(p2, p3, t)
	r0 := lerp64(q0, q1, t)
	r1 := lerp64(q1, q2, t)
	sPt := lerp64(r0, r1, t)

	if !isFinite3F64(q0) || !isFinite3F64(q2) || !isFinite3F64(r0) || !isFinite3F64(r1) || !isFinite3F64(sPt) {
		return nil, -1, false
	}

	out := slices.Clone(pts)
	nextIdx := (seg + 1) % len(pts)
	out[seg].Out = [3]float32{
		normZero32(float32(q0[0] - p0[0])),
		normZero32(float32(q0[1] - p0[1])),
		normZero32(float32(q0[2] - p0[2])),
	}
	out[nextIdx].In = [3]float32{
		normZero32(float32(q2[0] - p3[0])),
		normZero32(float32(q2[1] - p3[1])),
		normZero32(float32(q2[2] - p3[2])),
	}
	tiltA := float64(pts[seg].Tilt)
	tiltB := float64(pts[nextIdx].Tilt)
	inserted := normalizePath3DPoint(sceneformat.Path3DPoint{
		P: vec32(sPt),
		In: [3]float32{
			float32(r0[0] - sPt[0]),
			float32(r0[1] - sPt[1]),
			float32(r0[2] - sPt[2]),
		},
		Out: [3]float32{
			float32(r1[0] - sPt[0]),
			float32(r1[1] - sPt[1]),
			float32(r1[2] - sPt[2]),
		},
		Tilt: float32(tiltA + (tiltB-tiltA)*t),
	})
	if !isFinitePath3DPoint(out[seg]) || !isFinitePath3DPoint(out[nextIdx]) || !isFinitePath3DPoint(inserted) {
		return nil, -1, false
	}
	insertAt := seg + 1
	out = slices.Insert(out, insertAt, inserted)
	return out, insertAt, true
}

// ShowPath3DTiltTicks reports whether tilt normal ticks are rendered along selected Path3D curves.
func (e *Editor) ShowPath3DTiltTicks() bool {
	if e == nil {
		return true
	}
	return !e.hidePath3DTiltTicks
}

// SetShowPath3DTiltTicks toggles rendering of tilt normal ticks along selected Path3D curves.
func (e *Editor) SetShowPath3DTiltTicks(show bool) {
	if e == nil || e.hidePath3DTiltTicks == !show {
		return
	}
	e.hidePath3DTiltTicks = !show
	e.notify()
}

func (e *Editor) path3DWorldMatrix(obj *sceneformat.ObjectDoc) aff3 {
	posed := e.posed3D(obj)
	return e.parentWorld3D(obj.ID).mul(local3(posed))
}

func (e *Editor) path3DHandlesEnabled() bool {
	if e == nil || e.ViewMode != ViewMode3D || e.gizmo3DBlocked() || e.SelectionCount() != 1 || !e.OverlayLegendKindEnabled(OverlayLegendSelection) {
		return false
	}
	if e.Tool == ToolPlace || e.Tool == ToolPlugin || isTileTool(e.Tool) {
		return false
	}
	obj, _ := e.SelectedObject()
	return obj != nil && obj.Path3D != nil && len(obj.Path3D.Points) >= 2 && !e.viewportFrozen(obj.ID)
}

// SamplePath3DWorld tessellates objectID's Path3D cubic Bézier curve in world space with
// parallel-transported, tilt-rolled up vectors (stepsPerSeg defaults to 24 when <= 0).
func (e *Editor) SamplePath3DWorld(objectID string, stepsPerSeg int) []Path3DCurveSample3D {
	if e == nil || e.Doc == nil || objectID == "" {
		return nil
	}
	obj, _ := e.FindResolvedObject(objectID)
	if obj == nil || obj.Path3D == nil || len(obj.Path3D.Points) < 2 {
		return nil
	}
	world := e.path3DWorldMatrix(obj)
	return tessellatePath3DWorld(obj.Path3D, world, stepsPerSeg)
}

// Path3DHandles returns all interactive discrete 3D viewport handles (knots, tangent handles,
// and segment midpoint insertion hints) for the currently selected Path3D object.
func (e *Editor) Path3DHandles() []Path3DHandle {
	if !e.path3DHandlesEnabled() {
		return nil
	}
	obj, _ := e.SelectedObject()
	if obj == nil || obj.Path3D == nil || len(obj.Path3D.Points) < 2 {
		return nil
	}
	world := e.path3DWorldMatrix(obj)
	pts := obj.Path3D.Points
	out := make([]Path3DHandle, 0, len(pts)*3+len(pts))
	draggingThis := e.drag3D.kind == drag3DHandle && e.drag3D.objectID == obj.ID

	add := func(kind Handle3DKind, idx int, param float64, local [3]float64) {
		wp := world.point(local)
		if !isFinite3F64(wp) {
			return
		}
		out = append(out, Path3DHandle{
			ObjectID: obj.ID,
			Kind:     kind,
			Index:    idx,
			Param:    param,
			WorldPos: vec32(wp),
		})
	}

	for i, pt := range pts {
		p := vec64(pt.P)
		add(Handle3DPathKnot, i, 0, p)
		draggingIn := draggingThis && e.drag3D.handle == Handle3DPathIn && e.drag3D.pathIndex == i
		if pt.In != ([3]float32{}) || draggingIn {
			add(Handle3DPathIn, i, 0, add64(p, vec64(pt.In)))
		}
		draggingOut := draggingThis && e.drag3D.handle == Handle3DPathOut && e.drag3D.pathIndex == i
		if pt.Out != ([3]float32{}) || draggingOut {
			add(Handle3DPathOut, i, 0, add64(p, vec64(pt.Out)))
		}
	}

	segs := path3DSegmentCount(len(pts), obj.Path3D.Closed)
	for seg := range segs {
		p0, p1, p2, p3 := path3DSegmentLocalControlPoints(pts, seg)
		mid := evalCubicBezier3D64(p0, p1, p2, p3, 0.5)
		add(Handle3DPathInsert, seg, 0.5, mid)
	}
	return out
}

// closestPointOnCubicBezier3DScreen performs coarse sampling plus golden-section refinement in
// projected screen space for a 3D cubic Bézier segment (w0..w3) in world space.
func closestPointOnCubicBezier3DScreen(
	vc view3DCam,
	w0, w1, w2, w3 [3]float64,
	sx, sy, w, h float32,
) (bestT float64, bestWorld [3]float32, bestDist float64, bestDepth float32, ok bool) {
	const minT, maxT = 0.02, 0.98
	evalDist := func(t float64) (d2 float64, wp [3]float32, depth float32, vis bool) {
		p := evalCubicBezier3D64(w0, w1, w2, w3, t)
		if !isFinite3F64(p) {
			return math.Inf(1), [3]float32{}, 0, false
		}
		wp = vec32(p)
		px, py, dep, visible := vc.project(wp, w, h)
		if !visible {
			return math.Inf(1), wp, dep, false
		}
		dx := float64(sx - px)
		dy := float64(sy - py)
		return dx*dx + dy*dy, wp, dep, true
	}

	bestD2 := math.Inf(1)
	bestT = 0.5
	found := false
	for i := range path3DPickSamples + 1 {
		t := minT + (maxT-minT)*float64(i)/float64(path3DPickSamples)
		d2, wp, dep, vis := evalDist(t)
		if vis && (!found || d2 < bestD2) {
			found = true
			bestD2 = d2
			bestT = t
			bestWorld = wp
			bestDepth = dep
		}
	}
	if !found {
		return 0, [3]float32{}, 0, 0, false
	}

	step := (maxT - minT) / float64(path3DPickSamples)
	lo := max(minT, bestT-step)
	hi := min(maxT, bestT+step)
	const invPhi = 0.6180339887498949
	const invPhi2 = 0.3819660112501051
	c := lo + invPhi2*(hi-lo)
	d := lo + invPhi*(hi-lo)
	fc, _, _, _ := evalDist(c)
	fd, _, _, _ := evalDist(d)
	for range path3DScreenRefineIterations {
		if fc < fd {
			hi = d
			d = c
			fd = fc
			c = lo + invPhi2*(hi-lo)
			fc, _, _, _ = evalDist(c)
		} else {
			lo = c
			c = d
			fc = fd
			d = lo + invPhi*(hi-lo)
			fd, _, _, _ = evalDist(d)
		}
	}
	candT := 0.5 * (lo + hi)
	if d2, wp, dep, vis := evalDist(candT); vis && d2 <= bestD2 {
		bestT = candT
		bestD2 = d2
		bestWorld = wp
		bestDepth = dep
	}
	return bestT, bestWorld, math.Sqrt(bestD2), bestDepth, true
}

// PickPath3DHandle hit-tests interactive Path3D knot, tangent, and curve-insertion handles
// on the currently selected Path3D object at viewport pixel (sx, sy).
func (e *Editor) PickPath3DHandle(sx, sy, w, h float32) (Path3DHandle, bool) {
	if !e.path3DHandlesEnabled() || w <= 0 || h <= 0 || !isFiniteFloat32(sx) || !isFiniteFloat32(sy) {
		return Path3DHandle{}, false
	}
	handles := e.Path3DHandles()
	if len(handles) == 0 {
		return Path3DHandle{}, false
	}
	vc := e.activeView3DCam(w, h)

	// 1. Prioritize discrete knot and tangent handles over continuous curve insertion.
	bestIdx := -1
	bestDist := float64(handle3DHitRadius)
	bestDepth := float32(math.Inf(1))
	for i, hd := range handles {
		if hd.Kind == Handle3DPathInsert {
			continue
		}
		px, py, depth, vis := vc.project(hd.WorldPos, w, h)
		if !vis {
			continue
		}
		d := math.Hypot(float64(sx-px), float64(sy-py))
		if d > float64(handle3DHitRadius) {
			continue
		}
		better := false
		if bestIdx < 0 || d < bestDist-1e-3 {
			better = true
		} else if math.Abs(d-bestDist) <= 1e-3 {
			candIsKnot := hd.Kind == Handle3DPathKnot
			bestIsKnot := handles[bestIdx].Kind == Handle3DPathKnot
			if candIsKnot != bestIsKnot {
				better = candIsKnot
			} else {
				better = depth < bestDepth
			}
		}
		if better {
			bestIdx = i
			bestDist = d
			bestDepth = depth
		}
	}
	if bestIdx >= 0 {
		return handles[bestIdx], true
	}

	// 2. Continuous closest-point search along every cubic Bézier segment for exact t insertion.
	obj, _ := e.SelectedObject()
	if obj == nil || obj.Path3D == nil || len(obj.Path3D.Points) < 2 {
		return Path3DHandle{}, false
	}
	world := e.path3DWorldMatrix(obj)
	pts := obj.Path3D.Points
	segs := path3DSegmentCount(len(pts), obj.Path3D.Closed)
	var best Path3DHandle
	bestCurveDist := float64(path3DCurvePickRadius)
	bestCurveDepth := float32(math.Inf(1))
	found := false
	for seg := range segs {
		p0, p1, p2, p3 := path3DSegmentLocalControlPoints(pts, seg)
		w0, w1, w2, w3 := world.point(p0), world.point(p1), world.point(p2), world.point(p3)
		t, wp, dist, depth, ok := closestPointOnCubicBezier3DScreen(vc, w0, w1, w2, w3, sx, sy, w, h)
		if !ok || dist > float64(path3DCurvePickRadius) {
			continue
		}
		if !found || dist < bestCurveDist-1e-3 || (math.Abs(dist-bestCurveDist) <= 1e-3 && depth < bestCurveDepth) {
			found = true
			bestCurveDist = dist
			bestCurveDepth = depth
			best = Path3DHandle{
				ObjectID: obj.ID,
				Kind:     Handle3DPathInsert,
				Index:    seg,
				Param:    t,
				WorldPos: wp,
			}
		}
	}
	return best, found
}

// ActivePath3DHandle returns the Path3D handle currently being dragged, if any.
func (e *Editor) ActivePath3DHandle() (Path3DHandle, bool) {
	if e == nil || e.drag3D.kind != drag3DHandle || !isPath3DHandleKind(e.drag3D.handle) {
		return Path3DHandle{}, false
	}
	return Path3DHandle{
		ObjectID: e.drag3D.objectID,
		Kind:     e.drag3D.handle,
		Index:    e.drag3D.pathIndex,
	}, true
}

// BeginPath3DHandleDrag starts dragging a specific Path3D handle from viewport pixel (sx, sy).
func (e *Editor) BeginPath3DHandleDrag(h Path3DHandle, sx, sy, w, hgt float32) bool {
	if e == nil || !e.path3DHandlesEnabled() || !isPath3DHandleKind(h.Kind) || w <= 0 || hgt <= 0 || !isFiniteFloat32(sx) || !isFiniteFloat32(sy) {
		return false
	}
	obj, _ := e.SelectedObject()
	if obj == nil || obj.ID != h.ObjectID || obj.Path3D == nil || len(obj.Path3D.Points) < 2 {
		return false
	}
	if e.viewportFrozen(obj.ID) || e.checkAgentTouchLock(obj.ID) != nil {
		return false
	}
	world := e.path3DWorldMatrix(obj)
	worldInv, ok := world.invert()
	if !ok {
		return false
	}

	info := e.ObjectOverrideInfo(obj.ID)
	var (
		oldOv     sceneformat.ObjectOverride
		hadOld    bool
		wasNilMap bool
		prevVer   int
	)
	if info.Origin != ObjectLocal {
		if e.BuildErr != nil {
			e.report(e.BuildErr)
			return false
		}
		var okOv bool
		oldOv, hadOld, wasNilMap, okOv = e.currentOverrideFor(e.Doc, info)
		if !okOv {
			return false
		}
		prevVer = e.Doc.Version
	}

	origPath := clonePath3DDoc(obj.Path3D)
	dragBase := clonePath3DDoc(obj.Path3D)
	handleKind := h.Kind
	knotIdx := h.Index
	inserted := false
	changed := false
	var handleWorldPt [3]float64

	if handleKind == Handle3DPathInsert {
		nextPts, insertAt, subdivided := subdividePath3DPoints(origPath.Points, origPath.Closed, h.Index, h.Param)
		if !subdivided {
			return false
		}
		dragBase.Points = nextPts
		handleKind = Handle3DPathKnot
		knotIdx = insertAt
		inserted = true
		changed = true
		handleWorldPt = world.point(vec64(nextPts[insertAt].P))
		if !isFinite3F64(handleWorldPt) {
			return false
		}
	} else {
		if knotIdx < 0 || knotIdx >= len(origPath.Points) {
			return false
		}
		pt := origPath.Points[knotIdx]
		localPt := vec64(pt.P)
		switch handleKind {
		case Handle3DPathIn:
			localPt = add64(localPt, vec64(pt.In))
		case Handle3DPathOut:
			localPt = add64(localPt, vec64(pt.Out))
		}
		handleWorldPt = world.point(localPt)
		if !isFinite3F64(handleWorldPt) {
			return false
		}
	}

	vc := e.activeView3DCam(w, hgt)
	orig32, dir32 := vc.screenRay(sx, sy, w, hgt)
	orig, dir := vec64(orig32), vec64(dir32)
	planeN := vc.forward
	grabWorld, hitOK := intersectRayPlane64(orig, dir, handleWorldPt, planeN)
	if !hitOK || !isFinite3F64(grabWorld) {
		grabWorld = handleWorldPt
	}
	grabLocal := worldInv.point(grabWorld)
	if !isFinite3F64(grabLocal) {
		return false
	}

	st := drag3DState{
		kind:            drag3DHandle,
		handle:          handleKind,
		objectID:        obj.ID,
		startSX:         sx,
		startSY:         sy,
		lastSX:          sx,
		lastSY:          sy,
		vpW:             w,
		vpH:             hgt,
		handlePlanePt:   handleWorldPt,
		handlePlaneN:    planeN,
		pathIndex:       knotIdx,
		pathInserted:    inserted,
		pathChanged:     changed,
		pathOrig:        origPath,
		pathDragBase:    dragBase,
		pathCurrent:     clonePath3DDoc(dragBase),
		pathWorldInv:    worldInv,
		pathGrabLocal:   grabLocal,
		overrideInfo:    info,
		overrideOld:     oldOv,
		overrideHadOld:  hadOld,
		overrideWasNil:  wasNilMap,
		overridePrevVer: prevVer,
	}

	e.drag3D = st
	e.selectedPath3DKnot = selectedPath3DKnot{objectID: obj.ID, index: knotIdx}
	if inserted {
		e.writePath3DDragLive(st, st.pathCurrent)
		e.Rebuild()
	}
	e.Status = "Edit Path3D (" + handleKind.String() + ")"
	e.notify()
	return true
}

func (e *Editor) writePath3DDragLive(st drag3DState, val *sceneformat.Path3DDoc) {
	if st.overrideInfo.Origin != ObjectLocal {
		nextOv := cloneResolvedObjectOverride(st.overrideOld)
		nextOv.Path3D = clonePath3DDoc(val)
		if e.Doc.Version < sceneformat.CurrentVersion {
			e.Doc.Version = sceneformat.CurrentVersion
		}
		setOverrideOnDoc(e.Doc, st.overrideInfo, nextOv, !isEmptyObjectOverride(nextOv), st.overrideWasNil)
		return
	}
	if obj, _, _ := e.FindObject(st.objectID); obj != nil {
		obj.Path3D = clonePath3DDoc(val)
	}
}

func (e *Editor) restorePath3DDragLive(st drag3DState) bool {
	if st.overrideInfo.Origin != ObjectLocal {
		e.Doc.Version = st.overridePrevVer
		setOverrideOnDoc(e.Doc, st.overrideInfo, st.overrideOld, st.overrideHadOld, st.overrideWasNil)
		return true
	}
	if obj, _, _ := e.FindObject(st.objectID); obj != nil {
		obj.Path3D = clonePath3DDoc(st.pathOrig)
		return true
	}
	return false
}

func (e *Editor) updatePath3DHandleDrag(sx, sy float32, breakTangent bool) {
	if e == nil || e.playing || e.drag3D.kind != drag3DHandle || !isPath3DHandleKind(e.drag3D.handle) {
		return
	}
	if !isFiniteFloat32(sx) || !isFiniteFloat32(sy) {
		return
	}
	st := &e.drag3D
	obj, _ := e.FindResolvedObject(st.objectID)
	if obj == nil || st.pathDragBase == nil || st.pathIndex < 0 || st.pathIndex >= len(st.pathDragBase.Points) {
		e.CancelHandleDrag3D()
		return
	}
	vc := e.activeView3DCam(st.vpW, st.vpH)
	orig32, dir32 := vc.screenRay(sx, sy, st.vpW, st.vpH)
	orig, dir := vec64(orig32), vec64(dir32)
	hit, ok := intersectRayPlane64(orig, dir, st.handlePlanePt, st.handlePlaneN)
	if !ok || !isFinite3F64(hit) {
		d := len64(sub64(st.handlePlanePt, orig))
		hit = add64(orig, scale64(dir, d))
	}
	curLocal := st.pathWorldInv.point(hit)
	if !isFinite3F64(curLocal) {
		return
	}
	delta := sub64(curLocal, st.pathGrabLocal)
	if !isFinite3F64(delta) {
		return
	}

	next := clonePath3DDoc(st.pathDragBase)
	startPt := st.pathDragBase.Points[st.pathIndex]
	pt := startPt

	switch st.handle {
	case Handle3DPathKnot:
		nx, ny, nz := e.SnapPosition3D(
			float64(startPt.P[0])+delta[0],
			float64(startPt.P[1])+delta[1],
			float64(startPt.P[2])+delta[2],
		)
		pt.P = [3]float32{float32(nx), float32(ny), float32(nz)}

	case Handle3DPathIn:
		hx, hy, hz := e.SnapPosition3D(
			float64(startPt.P[0])+float64(startPt.In[0])+delta[0],
			float64(startPt.P[1])+float64(startPt.In[1])+delta[1],
			float64(startPt.P[2])+float64(startPt.In[2])+delta[2],
		)
		inOff := [3]float32{
			normZero32(float32(hx - float64(startPt.P[0]))),
			normZero32(float32(hy - float64(startPt.P[1]))),
			normZero32(float32(hz - float64(startPt.P[2]))),
		}
		pt.In = inOff
		if !breakTangent {
			pt.Out = [3]float32{
				normZero32(-inOff[0]),
				normZero32(-inOff[1]),
				normZero32(-inOff[2]),
			}
		} else {
			pt.Out = startPt.Out
		}

	case Handle3DPathOut:
		hx, hy, hz := e.SnapPosition3D(
			float64(startPt.P[0])+float64(startPt.Out[0])+delta[0],
			float64(startPt.P[1])+float64(startPt.Out[1])+delta[1],
			float64(startPt.P[2])+float64(startPt.Out[2])+delta[2],
		)
		outOff := [3]float32{
			normZero32(float32(hx - float64(startPt.P[0]))),
			normZero32(float32(hy - float64(startPt.P[1]))),
			normZero32(float32(hz - float64(startPt.P[2]))),
		}
		pt.Out = outOff
		if !breakTangent {
			pt.In = [3]float32{
				normZero32(-outOff[0]),
				normZero32(-outOff[1]),
				normZero32(-outOff[2]),
			}
		} else {
			pt.In = startPt.In
		}
	}

	pt = normalizePath3DPoint(pt)
	if !isFinitePath3DPoint(pt) {
		return
	}
	next.Points[st.pathIndex] = pt
	st.pathCurrent = next
	st.pathChanged = true
	st.lastSX = sx
	st.lastSY = sy
	e.writePath3DDragLive(*st, next)
	e.Rebuild()
	e.notify()
}

func (e *Editor) endPath3DHandleDrag() bool {
	if e == nil || e.drag3D.kind != drag3DHandle || !isPath3DHandleKind(e.drag3D.handle) {
		return false
	}
	st := e.drag3D
	e.drag3D = drag3DState{}
	if !e.restorePath3DDragLive(st) {
		e.notify()
		return false
	}
	if !st.pathChanged || st.pathCurrent == nil || (!st.pathInserted && reflect.DeepEqual(st.pathOrig, st.pathCurrent)) {
		e.Rebuild()
		e.notify()
		return false
	}
	if st.overrideInfo.Origin != ObjectLocal {
		// Rebuild so EditObjectDoc sees the restored pre-drag resolved state when computing override diffs.
		e.Rebuild()
	}
	beforeLen := e.History.Len()
	if err := e.SetObjectPath3D(st.objectID, st.pathCurrent); err != nil {
		e.Rebuild()
		e.report(err)
		return false
	}
	return e.History.Len() > beforeLen
}

func (e *Editor) cancelPath3DHandleDrag() {
	if e == nil || e.drag3D.kind != drag3DHandle || !isPath3DHandleKind(e.drag3D.handle) {
		return
	}
	st := e.drag3D
	e.drag3D = drag3DState{}
	if e.restorePath3DDragLive(st) {
		e.Rebuild()
	}
	if st.pathInserted {
		e.selectedPath3DKnot = selectedPath3DKnot{}
	}
	e.Status = "Cancelled " + st.handle.String()
	e.notify()
}

// SelectedPath3DPoint returns the currently selected Path3D knot on the selected 3D object, if any.
func (e *Editor) SelectedPath3DPoint() (objectID string, index int, ok bool) {
	if !e.path3DHandlesEnabled() || e.selectedPath3DKnot.objectID == "" || e.selectedPath3DKnot.objectID != e.SelectedID {
		return "", -1, false
	}
	obj, _ := e.SelectedObject()
	if obj == nil || obj.Path3D == nil || e.selectedPath3DKnot.index < 0 || e.selectedPath3DKnot.index >= len(obj.Path3D.Points) {
		return "", -1, false
	}
	return e.selectedPath3DKnot.objectID, e.selectedPath3DKnot.index, true
}

func (e *Editor) hasSelectedPath3DPoint() bool {
	_, _, ok := e.SelectedPath3DPoint()
	return ok
}

// SelectPath3DPoint selects knot index on objectID's Path3D in 3D mode.
func (e *Editor) SelectPath3DPoint(objectID string, index int) bool {
	if !e.path3DHandlesEnabled() || objectID == "" || objectID != e.SelectedID {
		return false
	}
	obj, _ := e.SelectedObject()
	if obj == nil || obj.Path3D == nil || index < 0 || index >= len(obj.Path3D.Points) {
		return false
	}
	e.selectedPath3DKnot = selectedPath3DKnot{
		objectID: objectID,
		index:    index,
	}
	e.inspectedPath3DKnot = e.selectedPath3DKnot
	e.notify()
	return true
}

func (e *Editor) inspectedPath3DPoint(objectID string, ptsLen int) int {
	if ptsLen <= 0 {
		return 0
	}
	if selID, selIdx, ok := e.SelectedPath3DPoint(); ok && selID == objectID && selIdx >= 0 && selIdx < ptsLen {
		return selIdx
	}
	if e != nil && e.inspectedPath3DKnot.objectID == objectID {
		idx := e.inspectedPath3DKnot.index
		if idx < 0 {
			return 0
		}
		if idx >= ptsLen {
			return ptsLen - 1
		}
		return idx
	}
	return 0
}

func (e *Editor) setInspectedPath3DPoint(objectID string, index int) {
	if e == nil || objectID == "" || index < 0 {
		return
	}
	next := selectedPath3DKnot{objectID: objectID, index: index}
	if e.inspectedPath3DKnot == next {
		return
	}
	e.inspectedPath3DKnot = next
	e.notify()
}

// ClearPath3DPointSelection clears any active Path3D knot selection without deselecting the object.
// Reports true only when a valid visible Path3D knot selection was active.
func (e *Editor) ClearPath3DPointSelection() bool {
	if e == nil {
		return false
	}
	wasValid := e.hasSelectedPath3DPoint()
	if e.selectedPath3DKnot.objectID != "" {
		e.selectedPath3DKnot = selectedPath3DKnot{}
		e.notify()
	}
	return wasValid
}

func (e *Editor) beginPath3DEdit(objectID string) (*sceneformat.ObjectDoc, error) {
	if e == nil || e.Doc == nil {
		return nil, errors.New("editor: no scene open")
	}
	if e.playing {
		return nil, ErrPlaying
	}
	if e.HistoryPreviewActive() {
		return nil, ErrHistoryPreview
	}
	if e.viewportFrozen(objectID) {
		return nil, fmt.Errorf("editor: object %q is locked or hidden", objectID)
	}
	if err := e.checkAgentTouchLock(objectID); err != nil {
		return nil, err
	}
	// Cancel any active 3D handle drag BEFORE reading obj so live drag/override mutations are restored first.
	e.CancelHandleDrag3D()
	obj, _ := e.FindResolvedObject(objectID)
	if obj == nil {
		return nil, fmt.Errorf("editor: object %q not found", objectID)
	}
	return obj, nil
}

// SetObjectPath3D replaces objectID's Path3D definition as a single undoable History step.
func (e *Editor) SetObjectPath3D(objectID string, path *sceneformat.Path3DDoc) error {
	if err := validatePath3DDoc(path); err != nil {
		return err
	}
	if _, err := e.beginPath3DEdit(objectID); err != nil {
		return err
	}
	cleaned := clonePath3DDoc(path)
	for i := range cleaned.Points {
		cleaned.Points[i] = normalizePath3DPoint(cleaned.Points[i])
	}
	return e.EditObjectDoc(objectID, "Edit Path3D on "+objectID, func(o *sceneformat.ObjectDoc) {
		o.Path3D = clonePath3DDoc(cleaned)
	})
}

// SetPath3DPoint updates knot index on objectID's Path3D as a single undoable History step.
func (e *Editor) SetPath3DPoint(objectID string, index int, pt sceneformat.Path3DPoint) error {
	if !isFinitePath3DPoint(pt) {
		return errors.New("editor: path3d point contains non-finite values")
	}
	obj, err := e.beginPath3DEdit(objectID)
	if err != nil {
		return err
	}
	if obj.Path3D == nil {
		return fmt.Errorf("editor: object %q has no Path3D", objectID)
	}
	if index < 0 || index >= len(obj.Path3D.Points) {
		return fmt.Errorf("editor: path3d point index %d out of range [0, %d)", index, len(obj.Path3D.Points))
	}
	cleaned := normalizePath3DPoint(pt)
	return e.EditObjectDoc(objectID, fmt.Sprintf("Edit Path3D point %d", index), func(o *sceneformat.ObjectDoc) {
		if o.Path3D != nil && index >= 0 && index < len(o.Path3D.Points) {
			o.Path3D.Points[index] = cleaned
		}
	})
}

// AddPath3DPoint appends a new knot to objectID's Path3D as one undoable History step and returns its index.
func (e *Editor) AddPath3DPoint(objectID string) (int, error) {
	obj, err := e.beginPath3DEdit(objectID)
	if err != nil {
		return -1, err
	}
	if obj.Path3D == nil {
		return -1, fmt.Errorf("editor: object %q has no Path3D", objectID)
	}
	pts := obj.Path3D.Points
	nextPos := [3]float32{0, 0, 0}
	if n := len(pts); n > 0 {
		last := pts[n-1].P
		dir := [3]float32{2, 0, 0}
		if n >= 2 {
			prev := pts[n-2].P
			d := sub64(vec64(last), vec64(prev))
			if len64(d) > 1e-4 {
				u := scale64(normalize64(d), 2)
				dir = vec32(u)
			}
		}
		nextPos = [3]float32{last[0] + dir[0], last[1] + dir[1], last[2] + dir[2]}
	}
	newIdx := len(pts)
	err = e.EditObjectDoc(objectID, "Add Path3D point", func(o *sceneformat.ObjectDoc) {
		if o.Path3D == nil {
			return
		}
		o.Path3D.Points = append(o.Path3D.Points, normalizePath3DPoint(sceneformat.Path3DPoint{P: nextPos}))
	})
	if err != nil {
		return -1, err
	}
	e.inspectedPath3DKnot = selectedPath3DKnot{objectID: objectID, index: newIdx}
	if e.path3DHandlesEnabled() && e.SelectedID == objectID {
		e.selectedPath3DKnot = selectedPath3DKnot{objectID: objectID, index: newIdx}
	}
	e.notify()
	return newIdx, nil
}

// InsertPath3DPoint subdivides cubic Bézier segment segmentIndex of objectID's Path3D at parameter
// t in (0, 1) using exact 3D De Casteljau subdivision (preserving curve geometry and interpolating Tilt)
// as a single undoable History step.
func (e *Editor) InsertPath3DPoint(objectID string, segmentIndex int, t float64) error {
	if math.IsNaN(t) || math.IsInf(t, 0) || t <= 0 || t >= 1 {
		return fmt.Errorf("editor: path3d insert parameter %v must be in (0, 1)", t)
	}
	obj, err := e.beginPath3DEdit(objectID)
	if err != nil {
		return err
	}
	if obj.Path3D == nil || len(obj.Path3D.Points) < minPath3DPoints {
		return fmt.Errorf("editor: object %q has no Path3D", objectID)
	}
	nextPts, insertAt, subdivided := subdividePath3DPoints(obj.Path3D.Points, obj.Path3D.Closed, segmentIndex, t)
	if !subdivided {
		return fmt.Errorf("editor: path3d segment index %d out of range", segmentIndex)
	}
	err = e.EditObjectDoc(objectID, "Insert Path3D point", func(o *sceneformat.ObjectDoc) {
		if o.Path3D != nil {
			o.Path3D.Points = slices.Clone(nextPts)
		}
	})
	if err != nil {
		return err
	}
	e.inspectedPath3DKnot = selectedPath3DKnot{objectID: objectID, index: insertAt}
	if e.path3DHandlesEnabled() && e.SelectedID == objectID {
		e.selectedPath3DKnot = selectedPath3DKnot{objectID: objectID, index: insertAt}
	}
	e.notify()
	return nil
}

// RemovePath3DPoint removes knot index from objectID's Path3D as a single undoable History step,
// refusing removals that would leave fewer than 2 knots.
func (e *Editor) RemovePath3DPoint(objectID string, index int) error {
	obj, err := e.beginPath3DEdit(objectID)
	if err != nil {
		return err
	}
	if obj.Path3D == nil {
		return fmt.Errorf("editor: object %q has no Path3D", objectID)
	}
	if index < 0 || index >= len(obj.Path3D.Points) {
		return fmt.Errorf("editor: path3d point index %d out of range [0, %d)", index, len(obj.Path3D.Points))
	}
	if len(obj.Path3D.Points) <= minPath3DPoints {
		return fmt.Errorf("editor: path3d must keep at least %d points", minPath3DPoints)
	}
	nextLen := len(obj.Path3D.Points) - 1
	err = e.EditObjectDoc(objectID, "Remove Path3D point", func(o *sceneformat.ObjectDoc) {
		if o.Path3D != nil && index >= 0 && index < len(o.Path3D.Points) && len(o.Path3D.Points) > minPath3DPoints {
			o.Path3D.Points = slices.Delete(o.Path3D.Points, index, index+1)
		}
	})
	if err != nil {
		return err
	}
	adjustKnot := func(k *selectedPath3DKnot) bool {
		if k.objectID != objectID {
			return false
		}
		switch {
		case index < k.index:
			k.index--
		case index == k.index && k.index >= nextLen:
			k.index = nextLen - 1
		}
		if k.index < 0 || k.index >= nextLen {
			*k = selectedPath3DKnot{}
		}
		return true
	}
	changed := adjustKnot(&e.selectedPath3DKnot)
	changed = adjustKnot(&e.inspectedPath3DKnot) || changed
	if changed {
		e.notify()
	}
	return nil
}

// DeleteSelectedPath3DPoint removes the currently selected Path3D knot on the selected 3D object.
func (e *Editor) DeleteSelectedPath3DPoint() error {
	objID, idx, ok := e.SelectedPath3DPoint()
	if !ok {
		return errors.New("editor: no path3d point selected")
	}
	return e.RemovePath3DPoint(objID, idx)
}

// SetPath3DClosed sets objectID's Path3D Closed loop flag as a single undoable History step.
func (e *Editor) SetPath3DClosed(objectID string, closed bool) error {
	obj, err := e.beginPath3DEdit(objectID)
	if err != nil {
		return err
	}
	if obj.Path3D == nil {
		return fmt.Errorf("editor: object %q has no Path3D", objectID)
	}
	return e.EditObjectDoc(objectID, "Set Path3D closed", func(o *sceneformat.ObjectDoc) {
		if o.Path3D != nil {
			o.Path3D.Closed = closed
		}
	})
}

// TogglePath3DClosed toggles objectID's Path3D Closed loop flag as a single undoable History step.
func (e *Editor) TogglePath3DClosed(objectID string) error {
	obj, err := e.beginPath3DEdit(objectID)
	if err != nil {
		return err
	}
	if obj.Path3D == nil {
		return fmt.Errorf("editor: object %q has no Path3D", objectID)
	}
	return e.SetPath3DClosed(objectID, !obj.Path3D.Closed)
}

func (e *Editor) selectedPath3DClosed() (objectID string, closed bool, ok bool) {
	if !e.path3DHandlesEnabled() {
		return "", false, false
	}
	obj, _ := e.SelectedObject()
	if obj == nil || obj.Path3D == nil {
		return "", false, false
	}
	return obj.ID, obj.Path3D.Closed, true
}

// drawPath3DHandles3D renders the tessellated 3D cubic Bézier spline, optional tilt normal ticks,
// tangent stems, midpoint insertion hints, and interactive knot/tangent handles.
func (e *Editor) drawPath3DHandles3D(d *core.Drawing, w, h float32, obj *sceneformat.ObjectDoc, vc view3DCam, spec theme.Palette) {
	if obj == nil || obj.Path3D == nil || len(obj.Path3D.Points) < 2 {
		return
	}
	world := e.path3DWorldMatrix(obj)
	samples := tessellatePath3DWorld(obj.Path3D, world, path3DSegmentSteps)
	if len(samples) >= 2 {
		// 1. Tessellated cubic Bézier curve.
		d.Save().SetStrokeColor(ui.Alpha(spec.Accent.Fg, 0.95)).SetLineWidth(2).BeginPath()
		hasSeg := false
		for i := 1; i < len(samples); i++ {
			if x0, y0, x1, y1, vis := vc.projectSegment(samples[i-1].Pos, samples[i].Pos, w, h); vis {
				d.MoveTo(x0, y0).LineTo(x1, y1)
				hasSeg = true
			}
		}
		if hasSeg {
			d.Stroke()
		}
		d.Restore()

		// 2. Parallel-transport tilt normal ticks along the curve.
		if e.ShowPath3DTiltTicks() {
			d.Save().SetStrokeColor(ui.Alpha(spec.Added.Fg, 0.75)).SetLineWidth(1.25).BeginPath()
			hasTick := false
			for i, s := range samples {
				if i%path3DTiltTickStride != 0 && i != len(samples)-1 {
					continue
				}
				u := vec64(s.Up)
				if !isFinite3F64(u) || len64(u) < 1e-5 {
					continue
				}
				tickLen := float64(e.GizmoLength3D(s.Pos)) * path3DTiltTickScale
				tip := vec32(add64(vec64(s.Pos), scale64(u, tickLen)))
				if x0, y0, x1, y1, vis := vc.projectSegment(s.Pos, tip, w, h); vis {
					d.MoveTo(x0, y0).LineTo(x1, y1)
					hasTick = true
				}
			}
			if hasTick {
				d.Stroke()
			}
			d.Restore()
		}
	}

	// Only draw interactive handle widgets when Path3D handles are active.
	if !e.path3DHandlesEnabled() {
		return
	}
	handles := e.Path3DHandles()
	active, hasActive := e.ActivePath3DHandle()
	selObj, selIdx, hasSel := e.SelectedPath3DPoint()

	// 3. Draw tangent handle stems first so knot diamonds and tangent circles sit cleanly on top.
	knotWorld := make(map[int][3]float32, len(obj.Path3D.Points))
	for _, hd := range handles {
		if hd.Kind == Handle3DPathKnot {
			knotWorld[hd.Index] = hd.WorldPos
		}
	}
	d.Save().SetStrokeColor(ui.Alpha(spec.Accent.Fg, 0.65)).SetLineWidth(1.25).BeginPath()
	hasStem := false
	for _, hd := range handles {
		if hd.Kind != Handle3DPathIn && hd.Kind != Handle3DPathOut {
			continue
		}
		kp, ok := knotWorld[hd.Index]
		if !ok {
			continue
		}
		if x0, y0, x1, y1, vis := vc.projectSegment(kp, hd.WorldPos, w, h); vis {
			d.MoveTo(x0, y0).LineTo(x1, y1)
			hasStem = true
		}
	}
	if hasStem {
		d.Stroke()
	}
	d.Restore()

	// 4. Midpoint insert hints (underneath discrete handles).
	for _, hd := range handles {
		if hd.Kind != Handle3DPathInsert {
			continue
		}
		px, py, _, vis := vc.project(hd.WorldPos, w, h)
		if !vis {
			continue
		}
		d.Save().SetFillColor(ui.Alpha(spec.Bg, 0.78)).SetStrokeColor(ui.Alpha(spec.Accent.Fg, 0.7)).SetLineWidth(1.2).
			BeginPath().Arc(px, py, path3DInsertMidRadius, 0, float32(2*math.Pi), false).Fill().Stroke().Restore()
	}

	// 5. Tangent handle circles.
	for _, hd := range handles {
		if hd.Kind != Handle3DPathIn && hd.Kind != Handle3DPathOut {
			continue
		}
		px, py, _, vis := vc.project(hd.WorldPos, w, h)
		if !vis {
			continue
		}
		isAct := hasActive && active.ObjectID == hd.ObjectID && active.Kind == hd.Kind && active.Index == hd.Index
		r := path3DTangentKnobRadius
		fill := spec.TextPrimary
		stroke := spec.Accent.Fg
		if isAct {
			r = path3DTangentActiveRadius
			fill = spec.Warning.Fg
			stroke = spec.Bg
		}
		d.Save().SetFillColor(fill).SetStrokeColor(stroke).SetLineWidth(1.5).
			BeginPath().Arc(px, py, r, 0, float32(2*math.Pi), false).Fill().Stroke().Restore()
	}

	// 6. Knot diamonds (topmost, with selected/active highlight).
	for _, hd := range handles {
		if hd.Kind != Handle3DPathKnot {
			continue
		}
		px, py, _, vis := vc.project(hd.WorldPos, w, h)
		if !vis {
			continue
		}
		isAct := hasActive && active.ObjectID == hd.ObjectID && active.Kind == Handle3DPathKnot && active.Index == hd.Index
		isSel := hasSel && selObj == hd.ObjectID && selIdx == hd.Index
		r := path3DKnotDiamondRadius
		fill := spec.TextPrimary
		stroke := spec.Accent.Fg
		if isAct || isSel {
			r = path3DKnotActiveRadius
			fill = spec.Warning.Fg
			stroke = spec.Bg
		}
		d.Save().SetFillColor(fill).SetStrokeColor(stroke).SetLineWidth(1.6).
			BeginPath().
			MoveTo(px, py-r).
			LineTo(px+r, py).
			LineTo(px, py+r).
			LineTo(px-r, py).
			ClosePath().
			Fill().Stroke().Restore()
	}
}
