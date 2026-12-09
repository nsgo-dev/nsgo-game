package gamewidget

import (
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func TestCanvasQuitConfirmationUsesCanvasInputAndCancelBack(t *testing.T) {
	open := true
	var answer []bool
	q := NewCanvasQuitConfirmation(CanvasQuitConfirmationOptions{
		Open: func() bool { return open },
		OnAnswer: func(proceed bool) {
			answer = append(answer, proceed)
			open = false
		},
	})
	bounds := core.Bounds{Size: core.Size{Width: 640, Height: 360}}
	q.Root.Layout(bounds)
	if q.Root.Focused() != q.cancel {
		t.Fatal("cancel was not initially focused")
	}
	if !q.save.Hidden {
		t.Fatal("save button should be hidden when Save callback is nil")
	}
	if !q.OnKeyDown(core.KeyEvent{Key: "Tab"}) || q.Root.Focused() != q.quit {
		t.Fatal("tab did not focus quit")
	}
	if !q.OnKeyDown(core.KeyEvent{Key: "Escape"}) || len(answer) != 1 || answer[0] {
		t.Fatalf("escape answer=%v", answer)
	}

	// Reopening resets focus back to Cancel automatically even though Quit was focused before.
	open = true
	if !q.OnKeyDown(core.KeyEvent{Key: "Return"}) || len(answer) != 2 || answer[1] {
		t.Fatalf("reopened return should cancel, answer=%v", answer)
	}

	// Lowercase esc and Back also cancel.
	for _, key := range []string{"esc", "back", "Back"} {
		open = true
		if !q.OnKeyDown(core.KeyEvent{Key: key}) || answer[len(answer)-1] {
			t.Fatalf("key %q did not cancel, answer=%v", key, answer)
		}
	}

	// Confirming Quit via keyboard Tab + PressEvent proceeds.
	open = true
	if !q.OnKeyDown(core.KeyEvent{Key: "Tab"}) || q.Root.Focused() != q.quit {
		t.Fatal("tab after reopen did not focus quit")
	}
	if !q.OnPress(core.PressEvent{Keyboard: true}) || len(answer) != 6 || !answer[5] {
		t.Fatalf("keyboard quit answer=%v", answer)
	}

	// While closed, inputs are ignored.
	if q.OnKeyDown(core.KeyEvent{Key: "Escape"}) || q.OnPress(core.PressEvent{Keyboard: true}) || q.Back() {
		t.Fatal("closed confirmation should not consume input")
	}
}

func TestCanvasQuitConfirmationActionNavigationAndSaveRetry(t *testing.T) {
	open := false
	canSave := false
	saveErr := errors.New("disk full")
	var reported error
	var saves int
	var answers []bool

	q := NewCanvasQuitConfirmation(CanvasQuitConfirmationOptions{
		Open: func() bool { return open },
		OnAnswer: func(proceed bool) {
			answers = append(answers, proceed)
			open = false
		},
		CanSave: func() bool { return canSave },
		Save: func() error {
			saves++
			if saves == 1 {
				return saveErr
			}
			return nil
		},
		Report: func(err error) { reported = err },
	})
	q.Root.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})

	// StepActions does nothing while closed.
	if q.StepActions(func(a NavAction) bool { return a == NavConfirm }) {
		t.Fatal("StepActions consumed input while closed")
	}

	// Open with CanSave == false: Save button stays hidden, NavDown wraps between Cancel and Quit.
	open = true
	if !q.StepActions(func(a NavAction) bool { return a == NavDown }) {
		t.Fatal("NavDown was not handled")
	}
	if !q.save.Hidden {
		t.Fatal("Save button should be hidden when CanSave returns false")
	}
	if q.Root.Focused() != q.quit {
		t.Fatalf("focused = %v, want quit", q.Root.Focused())
	}
	if !q.StepActions(func(a NavAction) bool { return a == NavDown }) || q.Root.Focused() != q.cancel {
		t.Fatal("NavDown should wrap to cancel when save is hidden")
	}

	// NavBack cancels from any focused button.
	if !q.HandleAction(NavDown) || q.Root.Focused() != q.quit {
		t.Fatal("HandleAction(NavDown) did not focus quit")
	}
	if !q.StepActions(func(a NavAction) bool { return a == NavBack }) {
		t.Fatal("NavBack was not handled")
	}
	if open || len(answers) != 1 || answers[0] {
		t.Fatalf("NavBack state: open=%v answers=%v", open, answers)
	}

	// Reopen with CanSave == true: focus resets to Cancel and Save is now navigable.
	canSave = true
	open = true
	if !q.HandleAction(NavDown) || q.Root.Focused() != q.quit {
		t.Fatalf("first NavDown after reopen focused %v, want quit", q.Root.Focused())
	}
	if q.save.Hidden {
		t.Fatal("Save button should be visible when CanSave returns true")
	}
	if !q.HandleAction(NavDown) || q.Root.Focused() != q.save {
		t.Fatalf("second NavDown focused %v, want save", q.Root.Focused())
	}

	// First save fails: dialog stays open, error label appears, Report is called.
	if !q.StepActions(func(a NavAction) bool { return a == NavConfirm }) {
		t.Fatal("NavConfirm on save was not handled")
	}
	if !open || saves != 1 || len(answers) != 1 || !errors.Is(reported, saveErr) {
		t.Fatalf("failed save: open=%v saves=%d answers=%v reported=%v", open, saves, answers, reported)
	}
	if q.saveFailed.Hidden {
		t.Fatal("save failure label remained hidden after failed save")
	}

	// Second save succeeds and answers true.
	if !q.StepActions(func(a NavAction) bool { return a == NavConfirm }) {
		t.Fatal("retry NavConfirm was not handled")
	}
	if open || saves != 2 || len(answers) != 2 || !answers[1] {
		t.Fatalf("retry save: open=%v saves=%d answers=%v", open, saves, answers)
	}

	// Reopening clears the previous save failure message and resets focus to Cancel.
	open = true
	q.Draw(&core.Drawing{}, core.Bounds{Size: core.Size{Width: 640, Height: 360}})
	if !q.saveFailed.Hidden {
		t.Fatal("save failure label was not cleared on reopen")
	}
	if q.Root.Focused() != q.cancel {
		t.Fatal("focus was not reset to cancel on reopen")
	}
}

func TestCanvasQuitConfirmationPointerAndTouch(t *testing.T) {
	open := true
	var answers []bool
	q := NewCanvasQuitConfirmation(CanvasQuitConfirmationOptions{
		Open: func() bool { return open },
		OnAnswer: func(proceed bool) {
			answers = append(answers, proceed)
			open = false
		},
	})
	bounds := core.Bounds{Size: core.Size{Width: 640, Height: 360}}
	q.Draw(&core.Drawing{}, bounds)

	// Pressing the modal backdrop outside the dialog consumes the press without closing it.
	if !q.OnPress(core.PressEvent{Position: core.Point{X: 2, Y: 2}}) {
		t.Fatal("backdrop press should be consumed by the modal backdrop panel")
	}
	if !open || len(answers) != 0 {
		t.Fatalf("backdrop press closed dialog: open=%v answers=%v", open, answers)
	}

	// Tapping the Quit button via OnPress proceeds.
	qb := q.quit.Bounds()
	quitCenter := core.Point{
		X: qb.Origin.X + qb.Size.Width/2,
		Y: qb.Origin.Y + qb.Size.Height/2,
	}
	if !q.OnPress(core.PressEvent{Position: quitCenter}) {
		t.Fatal("OnPress on quit button was not handled")
	}
	if open || len(answers) != 1 || !answers[0] {
		t.Fatalf("quit tap: open=%v answers=%v", open, answers)
	}

	// Reopen and click Cancel via OnPointerDown/OnPointerUp.
	open = true
	q.Draw(&core.Drawing{}, bounds)
	cb := q.cancel.Bounds()
	cancelCenter := core.Point{
		X: cb.Origin.X + cb.Size.Width/2,
		Y: cb.Origin.Y + cb.Size.Height/2,
	}
	if !q.OnPointerMove(cancelCenter) || !q.OnPointerDown(cancelCenter) || !q.OnPointerUp(cancelCenter) {
		t.Fatal("pointer sequence on cancel button was not handled")
	}
	if open || len(answers) != 2 || answers[1] {
		t.Fatalf("cancel pointer click: open=%v answers=%v", open, answers)
	}
}
