package gameui

import (
	"cmp"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// QuitConfirmation is an alert dialog for actions that would discard progress.
// It starts with Cancel focused. For controller navigation, enable
// gamepad.EnableFocusNavigation on the window and release gameplay input capture
// while the dialog is open. Canvas games that navigate menus through gameui
// input actions can use CanvasQuitConfirmation instead.
type QuitConfirmation struct {
	Open func() bool
	// OnAnswer receives true to proceed and false to cancel. Close the dialog
	// by making Open return false on either answer.
	OnAnswer func(proceed bool)
	// Save is optional. A failed save leaves the dialog open for retry.
	Save func() error
	// CanSave limits when Save and quit is shown. Nil allows it whenever Save is set.
	CanSave func() bool
	// Report receives a failed save for game-specific logging or feedback.
	Report func(error)

	// The captions can be localized or adapted for Restart and Quit to title.
	// Empty captions use English quit copy.
	Title, Description, CancelText, QuitText, SaveText, SaveFailedText string
}

// Render implements core.Node.
func (q QuitConfirmation) Render(cx *core.Scope) core.Node {
	if q.Open == nil || q.OnAnswer == nil {
		return core.View{}
	}
	saveFailed := core.NewSignal(cx, false)
	cx.Effect(func() {
		if !q.Open() {
			saveFailed.Set(false)
		}
	})
	answer := func(proceed bool) {
		if q.Open() {
			q.OnAnswer(proceed)
		}
	}
	canSave := func() bool {
		return q.Save != nil && (q.CanSave == nil || q.CanSave())
	}
	footer := []core.Node{
		ui.Button{
			TestID: "quit-confirmation-cancel", Text: cmp.Or(q.CancelText, "Cancel"),
			Variant: ui.ButtonSecondary, AutoFocus: true,
			OnPress: func() { answer(false) },
		},
		ui.Button{
			TestID: "quit-confirmation-quit", Text: cmp.Or(q.QuitText, "Quit"),
			Variant: ui.ButtonDanger,
			OnPress: func() { answer(true) },
		},
		core.Show{When: canSave, Then: func(*core.Scope) core.Node {
			return ui.Button{
				TestID: "quit-confirmation-save", Text: cmp.Or(q.SaveText, "Save and quit"),
				OnPress: func() {
					if !q.Open() || !canSave() {
						return
					}
					if err := q.Save(); err != nil {
						saveFailed.Set(true)
						if q.Report != nil {
							q.Report(err)
						}
						return
					}
					answer(true)
				},
			}
		}},
	}
	return ui.Dialog{
		TestID: "quit-confirmation", Role: core.RoleAlertDialog,
		Open: q.Open, NoCloseOnBackdropPress: true,
		OnConfirm: func() { answer(false) },
		OnOpenChange: func(open bool, reason base.Reason) {
			if !open && reason == base.ReasonCancel {
				answer(false)
			}
		},
		Title:       cmp.Or(q.Title, "Quit without saving?"),
		Description: cmp.Or(q.Description, "Progress since your last save will be lost."),
		Children: []core.Node{core.Show{When: saveFailed.Get, Then: func(cx *core.Scope) core.Node {
			return core.Text{
				TestID:  "quit-confirmation-save-error",
				Content: cmp.Or(q.SaveFailedText, "Could not save your progress. Try again or choose Cancel to keep playing."),
				Role:    core.RoleAlert, Style: ui.TypeBody, StyleFunc: func() core.Style { return core.Style{Color: ui.ColorsOf(cx).Danger()} },
			}
		}}},
		Footer: footer,
	}
}
