package editor_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

func TestEditorSmartObjectPlaceAddRemoveAndDragHandles(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "Town",
		VirtualWidth:  640,
		VirtualHeight: 360,
		Layers: []sceneformat.LayerDoc{
			{Name: "world", Space: sceneformat.SpaceWorld},
		},
	}
	ed, err := editor.New(doc, nil)
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	ed.DrawViewport(core.NewDrawing(nil), core.Size{Width: 640, Height: 360})

	// Place a smart object with two bench slots.
	id, err := ed.PlaceSmartObject("world", 320, 180, []sceneformat.SmartSlotDoc{
		{ID: "left", Offset: [2]float64{-24, 0}, Facing: math.Pi / 2, Tags: []string{"activity.rest.sit"}, Behavior: "sit"},
		{ID: "right", Offset: [2]float64{24, 0}, Facing: math.Pi / 2, Tags: []string{"activity.rest.sit"}, Behavior: "sit"},
	})
	if err != nil {
		t.Fatalf("PlaceSmartObject: %v", err)
	}
	if ed.SelectedID != id {
		t.Fatalf("SelectedID = %q, want %q", ed.SelectedID, id)
	}

	// Add a third slot and verify undo/redo.
	if err := ed.AddSmartSlot(id, sceneformat.SmartSlotDoc{Behavior: "rest"}); err != nil {
		t.Fatalf("AddSmartSlot: %v", err)
	}
	obj, _, _ := ed.FindObject(id)
	dbg, ok, err := sceneformat.ExtractSmartObject(obj, nil)
	if err != nil || !ok || len(dbg.Slots) != 3 {
		t.Fatalf("ExtractSmartObject after AddSmartSlot = %+v, ok=%v, err=%v", dbg, ok, err)
	}
	if !ed.Undo() {
		t.Fatal("Undo AddSmartSlot returned false")
	}
	dbg, ok, err = sceneformat.ExtractSmartObject(obj, nil)
	if err != nil || !ok || len(dbg.Slots) != 2 {
		t.Fatalf("slots after Undo = %d, want 2", len(dbg.Slots))
	}
	if !ed.Redo() {
		t.Fatal("Redo AddSmartSlot returned false")
	}
	if err := ed.RemoveSmartSlot(id, "slot_1"); err != nil {
		t.Fatalf("RemoveSmartSlot: %v", err)
	}
	dbg, ok, err = sceneformat.ExtractSmartObject(obj, nil)
	if err != nil || !ok || len(dbg.Slots) != 2 {
		t.Fatalf("slots after RemoveSmartSlot = %d, want 2", len(dbg.Slots))
	}

	// Pick and drag the "left" slot position handle.
	sx, sy := ed.WorldToCanvas(float32(dbg.Slots[0].WorldPos.X), float32(dbg.Slots[0].WorldPos.Y))
	if h := ed.PickGizmo2D(sx, sy); h != editor.Handle2DSmartSlot {
		t.Fatalf("PickGizmo2D on slot = %v, want Handle2DSmartSlot", h)
	}
	if h := ed.BeginDrag2D(sx, sy); h != editor.Handle2DSmartSlot {
		t.Fatalf("BeginDrag2D on slot = %v, want Handle2DSmartSlot", h)
	}
	tx, ty := ed.WorldToCanvas(320-40, 180+12)
	ed.UpdateDrag2D(tx, ty, false)
	if !ed.EndDrag2D() {
		t.Fatal("EndDrag2D reported no change")
	}
	dbg, _, err = sceneformat.ExtractSmartObject(obj, nil)
	if err != nil {
		t.Fatalf("ExtractSmartObject after drag: %v", err)
	}
	if !(math.Abs(dbg.Slots[0].LocalOffset[0]+40) <= 1) || !(math.Abs(dbg.Slots[0].LocalOffset[1]-12) <= 1) {
		t.Fatalf("dragged slot offset = %v, want ~[-40, 12]", dbg.Slots[0].LocalOffset)
	}

	// Pick and drag the facing handle of the "left" slot to point +X (facing ~ 0).
	sx, sy = ed.WorldToCanvas(float32(dbg.Slots[0].WorldPos.X), float32(dbg.Slots[0].WorldPos.Y))
	tipX := sx + float32(math.Cos(dbg.Slots[0].WorldFacing))*22
	tipY := sy + float32(math.Sin(dbg.Slots[0].WorldFacing))*22
	if h := ed.PickGizmo2D(tipX, tipY); h != editor.Handle2DSmartSlotFacing {
		t.Fatalf("PickGizmo2D on facing tip = %v, want Handle2DSmartSlotFacing", h)
	}
	if h := ed.BeginDrag2D(tipX, tipY); h != editor.Handle2DSmartSlotFacing {
		t.Fatalf("BeginDrag2D on facing tip = %v, want Handle2DSmartSlotFacing", h)
	}
	ed.UpdateDrag2D(sx+30, sy, false)
	if !ed.EndDrag2D() {
		t.Fatal("EndDrag2D on facing reported no change")
	}
	dbg, _, err = sceneformat.ExtractSmartObject(obj, nil)
	if err != nil {
		t.Fatalf("ExtractSmartObject after facing drag: %v", err)
	}
	if !(math.Abs(dbg.Slots[0].LocalFacing) <= 0.1) {
		t.Fatalf("dragged slot facing = %g, want ~0", dbg.Slots[0].LocalFacing)
	}

	// Undo restores facing, then second Undo restores offset.
	if !ed.Undo() {
		t.Fatal("Undo facing drag failed")
	}
	dbg, _, _ = sceneformat.ExtractSmartObject(obj, nil)
	if !(math.Abs(dbg.Slots[0].LocalFacing-math.Pi/2) <= 0.05) {
		t.Fatalf("facing after Undo = %g, want pi/2", dbg.Slots[0].LocalFacing)
	}

	// AddSmartSlot onto a plain object without a smart_object component is a single atomic undoable step.
	plainID, err := ed.PlaceObject("world", sceneformat.ObjectDoc{Name: "Plain Bench", X: 100, Y: 100})
	if err != nil {
		t.Fatalf("PlaceObject: %v", err)
	}
	if err := ed.AddSmartSlot(plainID, sceneformat.SmartSlotDoc{ID: "seat", Behavior: "sit"}); err != nil {
		t.Fatalf("AddSmartSlot on plain object: %v", err)
	}
	plainObj, _, _ := ed.FindObject(plainID)
	if _, has := plainObj.Components[sceneformat.SmartObjectComponentName]; !has {
		t.Fatal("AddSmartSlot did not attach smart_object component")
	}
	if !ed.Undo() {
		t.Fatal("Undo AddSmartSlot on plain object failed")
	}
	plainObj, _, _ = ed.FindObject(plainID)
	if _, has := plainObj.Components[sceneformat.SmartObjectComponentName]; has {
		t.Fatal("single Undo did not remove smart_object component added by AddSmartSlot")
	}
}
