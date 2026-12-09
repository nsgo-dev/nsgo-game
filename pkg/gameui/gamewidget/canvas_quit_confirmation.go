package gamewidget

import (
	"cmp"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
)

// CanvasQuitConfirmationOptions configures a quit confirmation drawn by a game canvas.
type CanvasQuitConfirmationOptions struct {
	Open func() bool
	// OnAnswer receives true to proceed and false to cancel. Close the confirmation
	// by making Open return false on either answer.
	OnAnswer func(proceed bool)
	// Save is optional. A failed save leaves the confirmation open for retry.
	Save func() error
	// CanSave limits when Save and quit is shown. Nil allows it whenever Save is set.
	CanSave func() bool
	// Report receives a failed save for game-specific logging or feedback.
	Report func(error)
	// Theme styles the confirmation. Nil uses DefaultTheme.
	Theme *Theme
	// The captions can be localized or adapted for Restart and Quit to title.
	// Empty captions use English quit copy.
	Title, Description, CancelText, QuitText, SaveText, SaveFailedText string
}

// CanvasQuitConfirmation is a gameui confirmation screen for canvas games.
// Its Root and Navigator use the same pointer, touch, keyboard, and gamepad
// input-action paths as other gameui screens without enabling native focus
// navigation. Cancel is focused whenever the confirmation opens, and NavBack,
// Back, or Escape cancels.
type CanvasQuitConfirmation struct {
	Root               *Root
	Navigator          *SpatialNavigator
	Open               func() bool
	OnAnswer           func(proceed bool)
	Save               func() error
	CanSave            func() bool
	Report             func(error)
	saveFailed         *Label
	cancel, quit, save *Button
	wasOpen            bool
}

// NewCanvasQuitConfirmation builds a navigable canvas confirmation screen.
func NewCanvasQuitConfirmation(opts CanvasQuitConfirmationOptions) *CanvasQuitConfirmation {
	q := &CanvasQuitConfirmation{
		Open:     opts.Open,
		OnAnswer: opts.OnAnswer,
		Save:     opts.Save,
		CanSave:  opts.CanSave,
		Report:   opts.Report,
	}
	q.saveFailed = &Label{
		Text:   cmp.Or(opts.SaveFailedText, "Could not save your progress. Try again or choose Cancel to keep playing."),
		Color:  core.RGB(0xf87171),
		Hidden: true,
	}
	q.cancel = &Button{
		Text:       cmp.Or(opts.CancelText, "Cancel"),
		Height:     44,
		FocusOrder: 1,
		OnClick:    func() { q.answer(false) },
	}
	q.quit = &Button{
		Text:       cmp.Or(opts.QuitText, "Quit"),
		Height:     44,
		FocusOrder: 2,
		OnClick:    func() { q.answer(true) },
	}
	q.save = &Button{
		Text:       cmp.Or(opts.SaveText, "Save and quit"),
		Height:     44,
		FocusOrder: 3,
		Hidden:     !q.canSave(),
		OnClick: func() {
			if !q.isOpen() || !q.canSave() {
				return
			}
			if err := q.Save(); err != nil {
				q.setSaveFailed(true)
				if q.Report != nil {
					q.Report(err)
				}
				return
			}
			q.answer(true)
		},
	}
	content := &VBox{
		Spacing: 12,
		Padding: core.All(16),
		Children: []Widget{
			&Label{Text: cmp.Or(opts.Title, "Quit without saving?"), Height: 28},
			&Label{Text: cmp.Or(opts.Description, "Progress since your last save will be lost."), Height: 24},
			q.saveFailed,
			q.cancel,
			q.quit,
			q.save,
		},
	}
	dialog := &Panel{
		Width: 360,
		Child: content,
	}
	backdrop := &Panel{
		Background:   core.RGBA(0x0b1220, 0.72),
		Border:       core.Transparent,
		CornerRadius: -1,
		Padding:      core.All(16),
		Align:        AlignCenter,
		Child:        dialog,
	}
	q.Root = NewRoot(backdrop)
	q.Root.Theme = opts.Theme
	q.Navigator = NewSpatialNavigator(q.Root)
	q.Navigator.OnBack = func() { q.Back() }
	q.Root.SetFocus(q.cancel)
	q.wasOpen = q.isOpen()
	return q
}

func (q *CanvasQuitConfirmation) isOpen() bool {
	return q != nil && q.Root != nil && q.Open != nil && q.Open()
}

func (q *CanvasQuitConfirmation) canSave() bool {
	return q != nil && q.Save != nil && (q.CanSave == nil || q.CanSave())
}

func (q *CanvasQuitConfirmation) relayoutIfSized() {
	if q.Root != nil && q.Root.bounds.Size.Width > 0 && q.Root.bounds.Size.Height > 0 {
		q.Root.Layout(q.Root.bounds)
	}
}

func (q *CanvasQuitConfirmation) setSaveFailed(failed bool) {
	if q.saveFailed == nil {
		return
	}
	wantHidden := !failed
	if q.saveFailed.Hidden == wantHidden {
		return
	}
	q.saveFailed.Hidden = wantHidden
	q.relayoutIfSized()
}

func (q *CanvasQuitConfirmation) syncSaveButton() {
	if q.save == nil {
		return
	}
	wantHidden := !q.canSave()
	if q.save.Hidden == wantHidden {
		return
	}
	q.save.Hidden = wantHidden
	q.relayoutIfSized()
}

func (q *CanvasQuitConfirmation) syncOpen() bool {
	if !q.isOpen() {
		if q != nil {
			q.wasOpen = false
			q.setSaveFailed(false)
		}
		return false
	}
	if !q.wasOpen {
		q.wasOpen = true
		q.setSaveFailed(false)
		q.syncSaveButton()
		q.Root.SetFocus(q.cancel)
		return true
	}
	q.syncSaveButton()
	if q.Root.Focused() == nil {
		q.Root.SetFocus(q.cancel)
	}
	return true
}

func (q *CanvasQuitConfirmation) answer(proceed bool) {
	if !q.isOpen() {
		return
	}
	if q.OnAnswer != nil {
		q.OnAnswer(proceed)
	}
	if !q.isOpen() {
		q.wasOpen = false
		q.setSaveFailed(false)
	}
}

// Draw renders the confirmation when Open is true and focuses Cancel when it opens.
func (q *CanvasQuitConfirmation) Draw(d *core.Drawing, bounds core.Bounds) {
	if !q.syncOpen() {
		return
	}
	q.Root.Draw(d, bounds)
}

// Back cancels the confirmation when it is open.
func (q *CanvasQuitConfirmation) Back() bool {
	if !q.syncOpen() {
		return false
	}
	q.answer(false)
	return true
}

// HandleAction dispatches a logical NavAction (from keyboard, gamepad, or virtual
// controls) through the confirmation when it is open. NavBack cancels.
func (q *CanvasQuitConfirmation) HandleAction(action NavAction) bool {
	if !q.syncOpen() {
		return false
	}
	if action == NavBack {
		return q.Back()
	}
	if q.Navigator == nil {
		return false
	}
	return q.Navigator.HandleAction(action)
}

// StepActions polls logical UI navigation actions (such as from input.Actions.JustPressed)
// and dispatches them in deterministic order while the confirmation is open.
func (q *CanvasQuitConfirmation) StepActions(pressed func(NavAction) bool) bool {
	if pressed == nil || !q.syncOpen() {
		return false
	}
	order := [6]NavAction{NavUp, NavDown, NavLeft, NavRight, NavConfirm, NavBack}
	handled := false
	for _, act := range order {
		if !q.isOpen() {
			break
		}
		if pressed(act) && q.HandleAction(act) {
			handled = true
		}
	}
	return handled
}

// OnPointerMove updates hover state for the confirmation when it is open.
func (q *CanvasQuitConfirmation) OnPointerMove(p core.Point) bool {
	if !q.syncOpen() {
		return false
	}
	return q.Root.OnPointerMove(p)
}

// OnPointerDown routes a pointer press start to the confirmation when it is open.
func (q *CanvasQuitConfirmation) OnPointerDown(p core.Point) bool {
	if !q.syncOpen() {
		return false
	}
	return q.Root.OnPointerDown(p)
}

// OnPointerUp finishes a pointer press on the confirmation when it is open.
func (q *CanvasQuitConfirmation) OnPointerUp(p core.Point) bool {
	if !q.syncOpen() {
		return false
	}
	return q.Root.OnPointerUp(p)
}

// OnPress routes a canvas press to the confirmation's gameui root.
func (q *CanvasQuitConfirmation) OnPress(ev core.PressEvent) bool {
	if !q.syncOpen() {
		return false
	}
	return q.Root.OnPress(ev)
}

// OnKeyDown routes keyboard navigation to the confirmation's root and cancels on Escape or Back.
func (q *CanvasQuitConfirmation) OnKeyDown(ev core.KeyEvent) bool {
	if !q.syncOpen() {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(ev.Key)) {
	case "escape", "esc", "back":
		return q.Back()
	default:
		return q.Root.OnKeyDown(ev)
	}
}
