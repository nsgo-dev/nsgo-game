package editor

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// AlignMode2D selects how AlignObjects2D aligns two or more selected 2D objects.
type AlignMode2D int

const (
	// AlignLeft aligns every selected object's left bound edge to the selection's leftmost edge.
	AlignLeft AlignMode2D = iota
	// AlignCenterX aligns every selected object's horizontal bound center to the selection's horizontal center.
	AlignCenterX
	// AlignRight aligns every selected object's right bound edge to the selection's rightmost edge.
	AlignRight
	// AlignTop aligns every selected object's top bound edge to the selection's topmost edge.
	AlignTop
	// AlignCenterY aligns every selected object's vertical bound center to the selection's vertical center.
	AlignCenterY
	// AlignBottom aligns every selected object's bottom bound edge to the selection's bottommost edge.
	AlignBottom
)

// String returns a human-readable label for the alignment mode.
func (m AlignMode2D) String() string {
	switch m {
	case AlignLeft:
		return "Left"
	case AlignCenterX:
		return "Center X"
	case AlignRight:
		return "Right"
	case AlignTop:
		return "Top"
	case AlignCenterY:
		return "Center Y"
	case AlignBottom:
		return "Bottom"
	default:
		return "Unknown"
	}
}

// DistributeAxis2D selects the axis along which DistributeObjects2D evenly spaces three or more selected 2D objects.
type DistributeAxis2D int

const (
	// DistributeHorizontal spaces selected objects evenly between the leftmost and rightmost objects.
	DistributeHorizontal DistributeAxis2D = iota
	// DistributeVertical spaces selected objects evenly between the topmost and bottommost objects.
	DistributeVertical
)

// String returns "Horizontal" or "Vertical".
func (a DistributeAxis2D) String() string {
	switch a {
	case DistributeHorizontal:
		return "Horizontal"
	case DistributeVertical:
		return "Vertical"
	default:
		return "Unknown"
	}
}

type alignItem2D struct {
	id          string
	order       int
	obj         *sceneformat.ObjectDoc
	space       sceneformat.Space
	bounds      rect2D // world-space axis-aligned bounding box
	parentChain aff2
	toParent    aff2
	layerPosX   float64
	layerPosY   float64
}

func (e *Editor) collectAlignItems2D() ([]alignItem2D, error) {
	draggable := e.draggableSelectedIDs()
	if len(draggable) == 0 {
		return nil, nil
	}
	scene := e.ActiveScene()
	if scene == nil {
		return nil, nil
	}
	items := make([]alignItem2D, 0, len(draggable))
	for i, id := range draggable {
		if err := e.checkAgentTouchLock(id); err != nil {
			return nil, err
		}
		if e.IsObjectPausedByPlan(id) {
			return nil, fmt.Errorf("editor: manual edits to %q are paused while the agent runs its plan", id)
		}
		bo := scene.Object(id)
		if bo == nil || bo.Doc == nil {
			continue
		}
		obj, layerName := e.FindResolvedObject(id)
		if obj == nil {
			continue
		}
		path := e.resolvedObjectPath(id)
		parentChain := chain2(path[:max(len(path)-1, 0)])
		toParent, ok := parentChain.invert()
		if !ok {
			continue
		}
		space, _, _ := e.layerSpaceAndParallax(layerName)
		pts := e.objectWorldCorners(bo, space, nil)
		if len(pts) == 0 {
			continue
		}
		b := rect2D{
			minX: float64(pts[0].X),
			minY: float64(pts[0].Y),
			maxX: float64(pts[0].X),
			maxY: float64(pts[0].Y),
		}
		valid := isFiniteFloat32(pts[0].X) && isFiniteFloat32(pts[0].Y)
		for _, pt := range pts[1:] {
			if !isFiniteFloat32(pt.X) || !isFiniteFloat32(pt.Y) {
				valid = false
				break
			}
			b.minX = min(b.minX, float64(pt.X))
			b.maxX = max(b.maxX, float64(pt.X))
			b.minY = min(b.minY, float64(pt.Y))
			b.maxY = max(b.maxY, float64(pt.Y))
		}
		if !valid {
			continue
		}
		lx0, ly0 := parentChain.apply(float64(obj.X), float64(obj.Y))
		items = append(items, alignItem2D{
			id:          id,
			order:       i,
			obj:         obj,
			space:       space,
			bounds:      b,
			parentChain: parentChain,
			toParent:    toParent,
			layerPosX:   lx0,
			layerPosY:   ly0,
		})
	}
	return items, nil
}

// targetLocalPosForWorldDelta computes the new parent-space (x, y) for item when shifted by world delta (wdx, wdy).
func (e *Editor) targetLocalPosForWorldDelta(item alignItem2D, wdx, wdy float64) (float32, float32, bool) {
	var nlx, nly float64
	if item.space == sceneformat.SpaceScreen {
		wx0, wy0 := e.ScreenToWorld(float32(item.layerPosX), float32(item.layerPosY))
		sx1, sy1 := e.WorldToScreen(float32(float64(wx0)+wdx), float32(float64(wy0)+wdy))
		nlx, nly = float64(sx1), float64(sy1)
	} else {
		nlx = item.layerPosX + wdx
		nly = item.layerPosY + wdy
	}
	nx, ny := item.toParent.apply(nlx, nly)
	fx, fy := float32(nx), float32(ny)
	if !isFiniteFloat32(fx) || !isFiniteFloat32(fy) {
		return 0, 0, false
	}
	if fx == 0 {
		fx = 0
	}
	if fy == 0 {
		fy = 0
	}
	return fx, fy, true
}

// AlignObjects2D aligns two or more selected, movable 2D objects according to mode in a single
// atomic undoable History step. Locked or hidden objects and descendants of other selected objects
// are skipped cleanly; fewer than 2 movable objects is a no-op returning nil.
func (e *Editor) AlignObjects2D(mode AlignMode2D) error {
	if e == nil || e.Doc == nil {
		return errors.New("editor: no scene open")
	}
	if e.playing {
		return ErrPlaying
	}
	if e.HistoryPreviewActive() {
		return ErrHistoryPreview
	}
	if e.ViewMode != ViewMode2D {
		return errors.New("editor: 2D align requires 2D view mode")
	}
	if mode < AlignLeft || mode > AlignBottom {
		return fmt.Errorf("editor: invalid 2D align mode %d", mode)
	}
	e.CancelDrag2D()
	e.CancelGuideDrag2D()

	items, err := e.collectAlignItems2D()
	if err != nil {
		return err
	}
	if len(items) < 2 {
		return nil
	}

	sel := items[0].bounds
	for _, it := range items[1:] {
		sel = sel.union(it.bounds)
	}

	type pendingMove struct {
		id     string
		nx, ny float32
	}
	var moves []pendingMove
	const eps = 1e-5
	for _, it := range items {
		var wdx, wdy float64
		switch mode {
		case AlignLeft:
			wdx = sel.minX - it.bounds.minX
		case AlignCenterX:
			wdx = sel.centerX() - it.bounds.centerX()
		case AlignRight:
			wdx = sel.maxX - it.bounds.maxX
		case AlignTop:
			wdy = sel.minY - it.bounds.minY
		case AlignCenterY:
			wdy = sel.centerY() - it.bounds.centerY()
		case AlignBottom:
			wdy = sel.maxY - it.bounds.maxY
		}
		if math.Abs(wdx) <= eps && math.Abs(wdy) <= eps {
			continue
		}
		nx, ny, ok := e.targetLocalPosForWorldDelta(it, wdx, wdy)
		if !ok || (nx == it.obj.X && ny == it.obj.Y) {
			continue
		}
		moves = append(moves, pendingMove{id: it.id, nx: nx, ny: ny})
	}
	if len(moves) == 0 {
		return nil
	}

	label := fmt.Sprintf("Align %s (%d objects)", mode.String(), len(items))
	if err := e.History.Group(label, func() error {
		for _, mv := range moves {
			if err := e.MoveObject(mv.id, mv.nx, mv.ny); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	e.Status = label
	e.notify()
	return nil
}

// DistributeObjects2D distributes three or more selected, movable 2D objects evenly between the outer
// objects along axis in a single atomic undoable History step. Locked or hidden objects and descendants
// of other selected objects are skipped cleanly; fewer than 3 movable objects is a no-op returning nil.
func (e *Editor) DistributeObjects2D(axis DistributeAxis2D) error {
	if e == nil || e.Doc == nil {
		return errors.New("editor: no scene open")
	}
	if e.playing {
		return ErrPlaying
	}
	if e.HistoryPreviewActive() {
		return ErrHistoryPreview
	}
	if e.ViewMode != ViewMode2D {
		return errors.New("editor: 2D distribute requires 2D view mode")
	}
	if axis != DistributeHorizontal && axis != DistributeVertical {
		return fmt.Errorf("editor: invalid 2D distribute axis %d", axis)
	}
	e.CancelDrag2D()
	e.CancelGuideDrag2D()

	items, err := e.collectAlignItems2D()
	if err != nil {
		return err
	}
	if len(items) < 3 {
		return nil
	}

	slices.SortFunc(items, func(a, b alignItem2D) int {
		if axis == DistributeHorizontal {
			if c := cmp.Compare(a.bounds.centerX(), b.bounds.centerX()); c != 0 {
				return c
			}
			if c := cmp.Compare(a.bounds.minX, b.bounds.minX); c != 0 {
				return c
			}
		} else {
			if c := cmp.Compare(a.bounds.centerY(), b.bounds.centerY()); c != 0 {
				return c
			}
			if c := cmp.Compare(a.bounds.minY, b.bounds.minY); c != 0 {
				return c
			}
		}
		return cmp.Compare(a.order, b.order)
	})

	// Equal-gap distribution between the outer bounding edges of the first and last sorted objects.
	// When all objects share the same extent along the axis, this yields identical equal-center spacing too.
	n := len(items)
	var firstMin, lastMax, sumExtents float64
	if axis == DistributeHorizontal {
		firstMin = items[0].bounds.minX
		lastMax = items[n-1].bounds.maxX
		for _, it := range items {
			sumExtents += it.bounds.width()
		}
	} else {
		firstMin = items[0].bounds.minY
		lastMax = items[n-1].bounds.maxY
		for _, it := range items {
			sumExtents += it.bounds.height()
		}
	}
	gap := ((lastMax - firstMin) - sumExtents) / float64(n-1)

	type pendingMove struct {
		id     string
		nx, ny float32
	}
	var moves []pendingMove
	const eps = 1e-5
	cursor := firstMin
	for i, it := range items {
		var extent float64
		if axis == DistributeHorizontal {
			extent = it.bounds.width()
		} else {
			extent = it.bounds.height()
		}
		if i > 0 && i < n-1 {
			var wdx, wdy float64
			if axis == DistributeHorizontal {
				wdx = cursor - it.bounds.minX
			} else {
				wdy = cursor - it.bounds.minY
			}
			if math.Abs(wdx) > eps || math.Abs(wdy) > eps {
				nx, ny, ok := e.targetLocalPosForWorldDelta(it, wdx, wdy)
				if ok && (nx != it.obj.X || ny != it.obj.Y) {
					moves = append(moves, pendingMove{id: it.id, nx: nx, ny: ny})
				}
			}
		}
		cursor += extent + gap
	}
	if len(moves) == 0 {
		return nil
	}

	label := fmt.Sprintf("Distribute %s (%d objects)", axis.String(), len(items))
	if err := e.History.Group(label, func() error {
		for _, mv := range moves {
			if err := e.MoveObject(mv.id, mv.nx, mv.ny); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	e.Status = label
	e.notify()
	return nil
}

// canAlign2D reports whether at least 2 movable objects are selected in 2D edit mode.
func (e *Editor) canAlign2D() bool {
	return e != nil && !e.fullWindowScreenOpen() && !e.playing && !e.HistoryPreviewActive() &&
		e.ViewMode == ViewMode2D && len(e.draggableSelectedIDs()) >= 2
}

// canDistribute2D reports whether at least 3 movable objects are selected in 2D edit mode.
func (e *Editor) canDistribute2D() bool {
	return e != nil && !e.fullWindowScreenOpen() && !e.playing && !e.HistoryPreviewActive() &&
		e.ViewMode == ViewMode2D && len(e.draggableSelectedIDs()) >= 3
}
