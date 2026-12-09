package gamewidget

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

// SystemKeyboardRequest describes the text field a SystemKeyboard edits.
type SystemKeyboardRequest struct {
	// Prompt is the field's placeholder, which Steam's keyboard shows as its description.
	Prompt string
	// Text is the field's current text.
	Text string
	// MaxLength is the field's limit in runes, or 0 for none.
	MaxLength int
	// Multiline reports a TextArea or a multiline TextField.
	Multiline bool
	// Secret reports a field that masks its text, such as a password.
	Secret bool
	// Keyboard is the field's keyboard kind.
	Keyboard KeyboardKind
	// Bounds is the field's window-space rectangle, which floating keyboards such as Steam's ShowFloatingGamepadTextInput use to stay clear of the field.
	Bounds core.Bounds
}

// SystemKeyboard opens a platform's own text-entry overlay for req, such as Steam's gamepad keyboard on a Steam Deck, and reports whether it opened. When it opened, it calls done exactly once, on the engine goroutine, with the entered text and whether the player submitted it; when it returns false, it never calls done. steamworks.Client.ShowTextInput opens Steam's keyboard in this shape.
type SystemKeyboard func(req SystemKeyboardRequest, done func(text string, submitted bool)) bool

// SystemKeyboardOpen reports whether a text field is waiting for Root.SystemKeyboard to return its text.
func (r *Root) SystemKeyboardOpen() bool {
	return r != nil && r.systemKeyboardTarget != nil
}

// openSystemKeyboard starts gamepad text entry for target through r.SystemKeyboard and reports whether the system keyboard took it, in which case OnScreenKeyboard stays closed.
func (r *Root) openSystemKeyboard(target textInputWidget) bool {
	if r == nil || r.SystemKeyboard == nil || target == nil {
		return false
	}
	if r.systemKeyboardTarget != nil {
		// Steam shows one keyboard at a time; a second confirm while it is open waits for the first result.
		return true
	}
	req := SystemKeyboardRequest{
		Prompt:    target.placeholderText(),
		Text:      target.textValue(),
		MaxLength: max(target.maxRuneLength(), 0),
		Multiline: target.isMultiline(),
		Secret:    target.isSecret(),
		Keyboard:  target.keyboardKind(),
		Bounds:    r.FieldWindowBounds(target),
	}
	r.systemKeyboardTarget = target
	if !r.SystemKeyboard(req, func(text string, submitted bool) { r.closeSystemKeyboard(target, text, submitted) }) {
		if r.systemKeyboardTarget == target {
			r.systemKeyboardTarget = nil
		}
		return false
	}
	return true
}

// closeSystemKeyboard applies the system keyboard's result to target as a user edit, so the field's filter, length limit, undo history and OnChange apply as they do for typed text.
func (r *Root) closeSystemKeyboard(target textInputWidget, text string, submitted bool) {
	if r.systemKeyboardTarget != target {
		return
	}
	r.systemKeyboardTarget = nil
	if !submitted || target.isDisabled() || target.isReadonly() {
		return
	}
	applyUserEdit(target, text, math.MaxInt)
	if r.OnScreenKeyboard != nil && r.OnScreenKeyboard.SubmitOnDone {
		target.fireSubmit(target.textValue())
	}
}
