package editor

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

const (
	smartSlotPickRadius       float32 = 9
	smartSlotFacingArrowLen   float32 = 22
	smartSlotFacingPickRadius float32 = 7
)

type smartSlotGizmo2D struct {
	origin     math2d.Vec2
	slotPos    []math2d.Vec2
	facingTips []math2d.Vec2
}

// PlaceSmartObject adds a new object with a smart_object component on layerName (defaulting to the
// first layer) at (x, y) with the given slots (or a single default slot when slots is empty) as one
// undoable step, selects it, and returns its ID.
func (e *Editor) PlaceSmartObject(layerName string, x, y float32, slots []sceneformat.SmartSlotDoc) (string, error) {
	if e == nil || e.Doc == nil {
		return "", errors.New("editor: no scene loaded")
	}
	if !isFiniteFloat32(x) || !isFiniteFloat32(y) {
		return "", errors.New("editor: smart object coordinates must be finite")
	}
	if layerName == "" {
		layerName = e.ActiveLayer
	}
	if len(slots) == 0 {
		slots = []sceneformat.SmartSlotDoc{
			{ID: "slot_1", Offset: [2]float64{0, 16}, Facing: -math.Pi / 2, Behavior: "interact"},
		}
	}
	if _, err := sceneformat.ParseSmartSlots(slots); err != nil {
		return "", err
	}
	obj := sceneformat.ObjectDoc{
		Name: "Smart Object",
		X:    x,
		Y:    y,
		Components: map[string]any{
			sceneformat.SmartObjectComponentName: map[string]any{
				"version": sceneformat.SmartObjectComponentVersion,
				"enabled": true,
				"slots":   cloneSmartSlotDocsEditor(slots),
			},
		},
	}
	return e.PlaceObject(layerName, obj)
}

// AddSmartSlot appends a new interaction slot to objID's smart_object component (attaching the
// component if not yet present) as one undoable step. When slot.ID is empty, a unique ID ("slot_1",
// "slot_2", ...) is generated automatically.
func (e *Editor) AddSmartSlot(objID string, slot sceneformat.SmartSlotDoc) error {
	if e == nil || e.Doc == nil {
		return errors.New("editor: no scene loaded")
	}
	obj, _, _ := e.FindObject(objID)
	if obj == nil {
		return fmt.Errorf("editor: object %q not found", objID)
	}
	existing := e.smartSlotsOf(obj)
	if slot.ID == "" {
		used := make(map[string]bool, len(existing))
		for _, sl := range existing {
			used[sl.ID] = true
		}
		for n := 1; ; n++ {
			cand := fmt.Sprintf("slot_%d", n)
			if !used[cand] {
				slot.ID = cand
				break
			}
		}
		if slot.Offset == [2]float64{0, 0} {
			slot.Offset = [2]float64{float64(len(existing)*20 - 10), 16}
		}
	}
	next := append(cloneSmartSlotDocsEditor(existing), slot)
	if _, err := sceneformat.ParseSmartSlots(next); err != nil {
		return err
	}
	if _, has := obj.Components[sceneformat.SmartObjectComponentName]; !has {
		return e.History.Group("Add Smart Slot", func() error {
			if err := e.SetComponentField(objID, sceneformat.SmartObjectComponentName, "version", sceneformat.SmartObjectComponentVersion); err != nil {
				return err
			}
			if err := e.SetComponentField(objID, sceneformat.SmartObjectComponentName, "enabled", true); err != nil {
				return err
			}
			return e.SetComponentField(objID, sceneformat.SmartObjectComponentName, "slots", next)
		})
	}
	return e.SetComponentField(objID, sceneformat.SmartObjectComponentName, "slots", next)
}

// RemoveSmartSlot removes the slot named slotID from objID's smart_object component as one undoable step.
func (e *Editor) RemoveSmartSlot(objID, slotID string) error {
	if e == nil || e.Doc == nil {
		return errors.New("editor: no scene loaded")
	}
	obj, _, _ := e.FindObject(objID)
	if obj == nil {
		return fmt.Errorf("editor: object %q not found", objID)
	}
	existing := e.smartSlotsOf(obj)
	idx := -1
	for i, sl := range existing {
		if sl.ID == slotID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("editor: smart slot %q not found on %q", slotID, objID)
	}
	next := slices.Delete(cloneSmartSlotDocsEditor(existing), idx, idx+1)
	return e.SetComponentField(objID, sceneformat.SmartObjectComponentName, "slots", next)
}

func (e *Editor) smartSlotsOf(obj *sceneformat.ObjectDoc) []sceneformat.SmartSlotDoc {
	if obj == nil || len(obj.Components) == 0 {
		return nil
	}
	cm, ok := obj.Components[sceneformat.SmartObjectComponentName].(map[string]any)
	if !ok {
		return nil
	}
	raw, ok := cm["slots"]
	if !ok || raw == nil {
		return nil
	}
	slots, err := sceneformat.ParseSmartSlots(raw)
	if err != nil {
		return nil
	}
	return slots
}

func cloneSmartSlotDocsEditor(xs []sceneformat.SmartSlotDoc) []sceneformat.SmartSlotDoc {
	if xs == nil {
		return nil
	}
	out := make([]sceneformat.SmartSlotDoc, len(xs))
	for i, sl := range xs {
		out[i] = sceneformat.SmartSlotDoc{
			ID:       sl.ID,
			Offset:   sl.Offset,
			OffsetZ:  sl.OffsetZ,
			Facing:   sl.Facing,
			Tags:     slices.Clone(sl.Tags),
			Behavior: sl.Behavior,
		}
		if sl.Params != nil {
			out[i].Params = cloneMap(sl.Params)
		}
	}
	return out
}

func (e *Editor) selectedSmartObjectGizmo() (smartSlotGizmo2D, bool) {
	if e == nil || e.Doc == nil || e.SelectedID == "" || e.SelectionCount() != 1 || e.playing {
		return smartSlotGizmo2D{}, false
	}
	obj, li, _ := e.FindObject(e.SelectedID)
	if obj == nil || e.viewportFrozen(e.SelectedID) {
		return smartSlotGizmo2D{}, false
	}
	if _, has := obj.Components[sceneformat.SmartObjectComponentName]; !has {
		return smartSlotGizmo2D{}, false
	}
	path := objectPath(e.Doc, e.SelectedID)
	if len(path) == 0 {
		return smartSlotGizmo2D{}, false
	}
	world := math2d.Identity()
	for _, o := range path {
		world = world.Mul(o.LocalTransform())
	}
	dbg, ok, err := sceneformat.ExtractSmartObject(obj, &world)
	if err != nil || !ok || len(dbg.Slots) == 0 {
		return smartSlotGizmo2D{}, false
	}
	space, px, py := e.layerSpaceAndParallax(e.Doc.Layers[li].Name)
	toCanvas := e.layerAffineFor(space, px, py)
	origin := toCanvas.TransformPoint(math2d.V2(float32(dbg.WorldOrigin.X), float32(dbg.WorldOrigin.Y)))
	g := smartSlotGizmo2D{
		origin:     origin,
		slotPos:    make([]math2d.Vec2, len(dbg.Slots)),
		facingTips: make([]math2d.Vec2, len(dbg.Slots)),
	}
	for i, sl := range dbg.Slots {
		sp := toCanvas.TransformPoint(math2d.V2(float32(sl.WorldPos.X), float32(sl.WorldPos.Y)))
		g.slotPos[i] = sp
		g.facingTips[i] = math2d.Vec2{
			X: sp.X + float32(math.Cos(sl.WorldFacing))*smartSlotFacingArrowLen,
			Y: sp.Y + float32(math.Sin(sl.WorldFacing))*smartSlotFacingArrowLen,
		}
	}
	return g, true
}

func (e *Editor) pickSmartSlotHandle2D(x, y float32) (GizmoHandle2D, int) {
	sg, ok := e.selectedSmartObjectGizmo()
	if !ok {
		return Handle2DNone, -1
	}
	p := math2d.Vec2{X: x, Y: y}
	for i, sp := range sg.slotPos {
		if vecLen(p.Sub(sp)) <= smartSlotPickRadius {
			return Handle2DSmartSlot, i
		}
	}
	for i, tip := range sg.facingTips {
		if vecLen(p.Sub(tip)) <= smartSlotFacingPickRadius {
			return Handle2DSmartSlotFacing, i
		}
	}
	return Handle2DNone, -1
}

func (e *Editor) beginSmartSlotDrag2D(h GizmoHandle2D, idx int, x, y float32) GizmoHandle2D {
	obj, li, _ := e.FindObject(e.SelectedID)
	if obj == nil || e.viewportFrozen(e.SelectedID) {
		return Handle2DNone
	}
	raw, ok := obj.Components[sceneformat.SmartObjectComponentName]
	if !ok {
		return Handle2DNone
	}
	cm, ok := raw.(map[string]any)
	if !ok {
		return Handle2DNone
	}
	path := objectPath(e.Doc, e.SelectedID)
	toLocal, ok := chain2(path).invert()
	if !ok {
		return Handle2DNone
	}
	space, px, py := e.layerSpaceAndParallax(e.Doc.Layers[li].Name)
	lx, ly := e.canvasToLayerFor(space, px, py, x, y)
	gx, gy := toLocal.apply(float64(lx), float64(ly))

	e.drag2D = drag2DState{
		handle:      h,
		objectID:    e.SelectedID,
		space:       space,
		parallaxX:   px,
		parallaxY:   py,
		toLocal:     toLocal,
		grab:        math2d.Vec2{X: float32(gx), Y: float32(gy)},
		compName:    sceneformat.SmartObjectComponentName,
		compBefore:  cloneMap(cm),
		vertexIndex: idx,
	}
	e.Status = h.String() + " " + e.SelectedID
	e.notify()
	return h
}

func (e *Editor) updateSmartSlotDrag2D(x, y float32) {
	st := &e.drag2D
	obj, _, _ := e.FindObject(st.objectID)
	if obj == nil || e.playing {
		e.drag2D = drag2DState{}
		e.notify()
		return
	}
	cm, ok := obj.Components[st.compName].(map[string]any)
	if !ok || cm == nil {
		return
	}
	slots := e.smartSlotsOf(obj)
	if st.vertexIndex < 0 || st.vertexIndex >= len(slots) {
		return
	}
	lx, ly := e.canvasToLayerFor(st.space, st.parallaxX, st.parallaxY, x, y)
	px, py := st.toLocal.apply(float64(lx), float64(ly))
	if math.IsNaN(px) || math.IsInf(px, 0) || math.IsNaN(py) || math.IsInf(py, 0) {
		return
	}

	next := cloneSmartSlotDocsEditor(slots)
	switch st.handle {
	case Handle2DSmartSlot:
		nx, ny := e.SnapPosition2D(px, py)
		next[st.vertexIndex].Offset = [2]float64{nx, ny}
	case Handle2DSmartSlotFacing:
		dx := px - next[st.vertexIndex].Offset[0]
		dy := py - next[st.vertexIndex].Offset[1]
		if math.Hypot(dx, dy) < 1e-4 {
			return
		}
		angle := e.SnapRotationRadians(math.Atan2(dy, dx))
		if math.IsNaN(angle) || math.IsInf(angle, 0) {
			return
		}
		next[st.vertexIndex].Facing = angle
	}
	cm["slots"] = next
	e.Rebuild()
	e.notify()
}

// drawSmartObjectOverlays2D renders smart_object interaction slots (connector lines, circular markers,
// directional facing arrows, and slot labels) in the 2D edit viewport.
func (e *Editor) drawSmartObjectOverlays2D(d *core.Drawing, scene *sceneformat.BuiltScene) {
	if d == nil || scene == nil || e.playing {
		return
	}
	p := e.activePalette()
	enabledStroke := p.Added.Edge
	enabledFill := ui.Alpha(p.Added.Edge, 0.28)
	disabledStroke := p.TextMuted
	disabledFill := ui.Alpha(p.TextMuted, 0.16)
	activeColor := p.Warning.Edge
	activeFill := ui.Alpha(p.Warning.Edge, 0.32)
	pillBg := p.PillBg
	pillText := p.TextPrimary

	for _, layer := range scene.Layers {
		if !layer.Visible {
			continue
		}
		toCanvas := e.layerAffineFor(layer.Space, layer.ParallaxX, layer.ParallaxY)
		var walk func(objs []*sceneformat.BuiltObject)
		walk = func(objs []*sceneformat.BuiltObject) {
			for _, bo := range objs {
				if bo == nil || bo.Doc == nil || viewFlagged(e.hidden, bo) {
					continue
				}
				if dbg, ok, err := sceneformat.ExtractSmartObject(bo.Doc, &bo.World); err == nil && ok && len(dbg.Slots) > 0 {
					selected := e.IsSelected(bo.ID)
					orig := toCanvas.TransformPoint(math2d.V2(float32(dbg.WorldOrigin.X), float32(dbg.WorldOrigin.Y)))
					ox, oy := orig.X, orig.Y
					stroke := enabledStroke
					fill := enabledFill
					if !dbg.Enabled {
						stroke = disabledStroke
						fill = disabledFill
					}

					for i, sl := range dbg.Slots {
						sp := toCanvas.TransformPoint(math2d.V2(float32(sl.WorldPos.X), float32(sl.WorldPos.Y)))
						sx, sy := sp.X, sp.Y
						slotStroke := stroke
						slotFill := fill
						if selected && e.drag2D.objectID == bo.ID && e.drag2D.handle.IsSmartSlot() && e.drag2D.vertexIndex == i {
							slotStroke = activeColor
							slotFill = activeFill
						}

						// Dashed connector from object origin to slot.
						d.Save()
						d.SetStrokeColor(slotStroke)
						d.SetLineWidth(1.25)
						d.SetLineDash(3, 3)
						d.BeginPath()
						d.MoveTo(ox, oy)
						d.LineTo(sx, sy)
						d.Stroke()
						d.Restore()

						// Facing direction arrow.
						cosF := float32(math.Cos(sl.WorldFacing))
						sinF := float32(math.Sin(sl.WorldFacing))
						tipX := sx + cosF*smartSlotFacingArrowLen
						tipY := sy + sinF*smartSlotFacingArrowLen
						headLen := float32(6)
						backX := tipX - cosF*headLen
						backY := tipY - sinF*headLen
						perpX := -sinF * 3.5
						perpY := cosF * 3.5

						d.Save()
						d.SetStrokeColor(slotStroke)
						d.SetLineWidth(1.75)
						d.BeginPath()
						d.MoveTo(sx, sy)
						d.LineTo(tipX, tipY)
						d.MoveTo(backX+perpX, backY+perpY)
						d.LineTo(tipX, tipY)
						d.LineTo(backX-perpX, backY-perpY)
						d.Stroke()

						// Slot circle marker.
						radius := float32(6)
						if selected {
							radius = 7
						}
						d.SetFillColor(slotFill)
						d.BeginPath()
						d.Arc(sx, sy, radius, 0, 2*math.Pi, false)
						d.Fill()
						d.SetStrokeColor(slotStroke)
						d.SetLineWidth(1.75)
						d.BeginPath()
						d.Arc(sx, sy, radius, 0, 2*math.Pi, false)
						d.Stroke()

						// Facing handle dot when selected.
						if selected {
							d.SetFillColor(slotStroke)
							d.BeginPath()
							d.Arc(tipX, tipY, 3, 0, 2*math.Pi, false)
							d.Fill()
						}

						// Slot label pill ("id" or "id · behavior"), positioned clear of the facing arrow.
						label := sl.ID
						if sl.Behavior != "" {
							label = sl.ID + " · " + sl.Behavior
						}
						font := core.Font{Size: 10, Weight: core.FontWeightMedium}
						tw := float32(utf8.RuneCountInString(label))*5.4 + 10
						th := float32(15)
						px := sx - tw/2
						py := sy + radius + 5
						if sinF > 0.5 {
							py = sy + smartSlotFacingArrowLen + 6
						}
						d.SetFillColor(pillBg)
						d.BeginPath()
						d.RoundRect(px, py, tw, th, 4)
						d.Fill()
						d.SetStrokeColor(slotStroke)
						d.SetLineWidth(1)
						d.BeginPath()
						d.RoundRect(px, py, tw, th, 4)
						d.Stroke()
						d.SetFillColor(pillText)
						d.FillText(label, px+5, py+11, font)
						d.Restore()
					}
				}
				if len(bo.Children) > 0 {
					walk(bo.Children)
				}
			}
		}
		walk(layer.Objects)
	}
}
