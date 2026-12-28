package gamewidget

import (
	"strings"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/internal/keyname"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
)

const maxTextFieldUndo = 64

type textEditSnapshot struct {
	text     string
	selStart int
	selEnd   int
}

type textInputWidget interface {
	Widget
	textFieldState() *textFieldState
	syncToBridge()
	isMultiline() bool
	isSecret() bool
	isReadonly() bool
	isDisabled() bool
	keyboardKind() KeyboardKind
	placeholderText() string
	testID() string
	textValue() string
	setTextValue(string)
	maxRuneLength() int
	textFilter() TextFilter
	fireChange(string)
	fireSubmit(string)
	fireFocus()
	fireBlur()
	attachRoot(*Root)
	attachedRoot() *Root
	placeCaretAt(p core.Point, theme *Theme)
	styleVariation() string
}

type textFieldState struct {
	selStart    int
	selEnd      int
	selInit     bool
	selDirty    bool
	scrollX     float32
	scrollY     float32
	composition core.Composition
	undoStack   []textEditSnapshot
	redoStack   []textEditSnapshot
	root        *Root
}

func (s *textFieldState) ensureSelection(text string) (int, int) {
	n := utf8.RuneCountInString(text)
	if !s.selInit {
		s.selStart = n
		s.selEnd = n
		s.selInit = true
		return n, n
	}
	s.selStart = clampInt(s.selStart, 0, n)
	s.selEnd = clampInt(s.selEnd, 0, n)
	return s.selStart, s.selEnd
}

func (s *textFieldState) orderedSelection(text string) (int, int) {
	a, b := s.ensureSelection(text)
	if a > b {
		return b, a
	}
	return a, b
}

func (s *textFieldState) pushUndo(text string) {
	a, b := s.ensureSelection(text)
	snap := textEditSnapshot{text: text, selStart: a, selEnd: b}
	if len(s.undoStack) > 0 && s.undoStack[len(s.undoStack)-1] == snap {
		return
	}
	if len(s.undoStack) >= maxTextFieldUndo {
		copy(s.undoStack, s.undoStack[1:])
		s.undoStack[len(s.undoStack)-1] = snap
	} else {
		s.undoStack = append(s.undoStack, snap)
	}
	s.redoStack = s.redoStack[:0]
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// TextField is a themed, focusable single-line (or multi-line when Multiline is true) text entry widget
// drawn in the gameui canvas and backed by a hidden native NSGo Input when attached via Root.AttachInput.
type TextField struct {
	// Text is the current committed text value.
	Text string
	// Placeholder is shown in muted color when Text and any active IME composition are empty.
	Placeholder string
	// MaxLength caps Text in runes; zero or less means unlimited.
	MaxLength int
	// Keyboard hints at the native keyboard type and on-screen keyboard layout.
	Keyboard KeyboardKind
	// Secret masks displayed characters (as for a password) and disables copy/cut.
	Secret bool
	// Multiline allows newline input and multi-line display; prefer TextArea for dedicated multi-line notes.
	Multiline bool
	// Readonly prevents edits while keeping focus, selection, and copy available.
	Readonly bool
	// Disabled prevents focus and editing.
	Disabled bool
	// Filter optionally restricts accepted runes; nil accepts printable runes (plus '\n' when Multiline).
	Filter TextFilter

	// OnChange is invoked when user input, paste, undo/redo, or the on-screen keyboard modifies Text.
	OnChange func(text string)
	// OnSubmit is invoked when the user submits the field (Enter in single-line, Ctrl/Cmd+Enter in multiline, or Submit()).
	OnSubmit func(text string)
	// OnFocus is invoked when the field gains focus.
	OnFocus func()
	// OnBlur is invoked when the field loses focus.
	OnBlur func()

	// TestID optionally sets the TestID on the backing native core.Input when this field is focused.
	TestID string
	// Variation names a Theme.Styles entry that styles this text field in place of the theme's text_field style.
	Variation string

	Font             core.Font
	Effects          text.TextEffects
	TextColor        core.Color
	PlaceholderColor core.Color
	Background       core.Color
	Border           core.Color
	CornerRadius     float32
	Padding          core.Edges
	FocusOrder       int
	Width            float32
	Height           float32
	MinWidth         float32
	MinHeight        float32
	Flex             float32
	Align            Align
	Hidden           bool
	Nav              NavOverrides
	DrawBackground   func(*core.Drawing, core.Bounds)
	FrameDrawer      FrameDrawer
	NineSlice        *NineSlice
	TextDrawer       TextDrawer

	Transform     Transform
	PointerFilter PointerFilter
	Tooltip       *Tooltip
	TooltipText   string
	Drag          *DragSource
	Drop          *DropTarget

	bounds core.Bounds
	state  textFieldState
}

// Bounds returns the text field's laid-out rectangle.
func (t *TextField) Bounds() core.Bounds { return t.bounds }

func (t *TextField) widgetTransform() *Transform { return &t.Transform }

func (t *TextField) spec() layoutSpec {
	return layoutSpec{
		Width:     t.Width,
		Height:    t.Height,
		MinWidth:  t.MinWidth,
		MinHeight: t.MinHeight,
		Flex:      t.Flex,
		Align:     t.Align,
		Hidden:    t.Hidden,
	}
}

func (t *TextField) focusable() bool                { return !t.Disabled && !t.Hidden }
func (t *TextField) focusOrder() int                { return t.FocusOrder }
func (t *TextField) childWidgets() []Widget         { return nil }
func (t *TextField) setBounds(r core.Bounds)        { t.bounds = r }
func (t *TextField) layout(b core.Bounds, _ *Theme) { t.bounds = b }

func (t *TextField) textFieldState() *textFieldState { return &t.state }
func (t *TextField) isMultiline() bool               { return t.Multiline }
func (t *TextField) isSecret() bool                  { return t.Secret }
func (t *TextField) isReadonly() bool                { return t.Readonly }
func (t *TextField) isDisabled() bool                { return t.Disabled }
func (t *TextField) keyboardKind() KeyboardKind      { return t.Keyboard }
func (t *TextField) placeholderText() string         { return t.Placeholder }
func (t *TextField) testID() string                  { return t.TestID }
func (t *TextField) textValue() string               { return t.Text }
func (t *TextField) setTextValue(s string)           { t.Text = s }
func (t *TextField) maxRuneLength() int              { return t.MaxLength }
func (t *TextField) textFilter() TextFilter          { return t.Filter }
func (t *TextField) attachRoot(r *Root)              { t.state.root = r }
func (t *TextField) attachedRoot() *Root             { return t.state.root }
func (t *TextField) styleVariation() string {
	return t.Variation
}
func (t *TextField) fireChange(s string) {
	if t.OnChange != nil {
		t.OnChange(s)
	}
}
func (t *TextField) fireSubmit(s string) {
	if t.OnSubmit != nil {
		t.OnSubmit(s)
	}
}
func (t *TextField) fireFocus() {
	if t.OnFocus != nil {
		t.OnFocus()
	}
}
func (t *TextField) fireBlur() {
	if t.OnBlur != nil {
		t.OnBlur()
	}
}
func (t *TextField) syncToBridge() {
	if t.state.root != nil {
		t.state.root.syncInputBridge()
	}
}

func (t *TextField) measure(theme *Theme) core.Size {
	return measureTextInputWidget(t, t.Font, t.Padding, 1, theme)
}

func (t *TextField) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	drawTextInputWidget(d, t, t.bounds, t.Font, t.Effects, t.TextColor, t.PlaceholderColor, t.Background, t.Border, t.CornerRadius, t.Padding, t.DrawBackground, t.FrameDrawer, t.NineSlice, t.TextDrawer, theme, state)
}

func (t *TextField) placeCaretAt(p core.Point, theme *Theme) {
	placeCaretInTextWidget(t, t.bounds, t.Font, t.Padding, p, theme)
}

// Value returns the field's current committed text.
func (t *TextField) Value() string { return t.Text }

// SetText sets the field's text after applying Filter and MaxLength, without firing OnChange.
func (t *TextField) SetText(s string) {
	setTextProgrammatic(t, s)
}

// Selection returns the current selection or caret range in rune offsets [start, end].
func (t *TextField) Selection() (start, end int) {
	return t.state.ensureSelection(t.Text)
}

// SetSelection sets the selection (or caret when start == end) in rune offsets and syncs the native input if focused.
func (t *TextField) SetSelection(start, end int) {
	setSelectionRange(t, start, end)
}

// SelectAll selects all runes in the field.
func (t *TextField) SelectAll() {
	t.SetSelection(0, utf8.RuneCountInString(t.Text))
}

// Composition returns the active IME composition state.
func (t *TextField) Composition() core.Composition { return t.state.composition }

// Composing reports whether an input method is currently composing text in the field.
func (t *TextField) Composing() bool { return t.state.composition.Composing }

// Insert inserts filtered text at the current caret or replaces the active selection.
func (t *TextField) Insert(text string) bool { return insertIntoTextWidget(t, text) }

// Backspace deletes the active selection or the rune before the caret.
func (t *TextField) Backspace() bool { return backspaceInTextWidget(t) }

// Delete deletes the active selection or the rune after the caret.
func (t *TextField) Delete() bool { return deleteInTextWidget(t) }

// Undo restores the previous text and selection state.
func (t *TextField) Undo() bool { return undoTextWidget(t) }

// Redo re-applies the last undone edit.
func (t *TextField) Redo() bool { return redoTextWidget(t) }

// CanUndo reports whether an undo step is available.
func (t *TextField) CanUndo() bool { return len(t.state.undoStack) > 0 }

// CanRedo reports whether a redo step is available.
func (t *TextField) CanRedo() bool { return len(t.state.redoStack) > 0 }

// Submit triggers OnSubmit with the current text.
func (t *TextField) Submit() { t.fireSubmit(t.Text) }

// Copy writes the selected text to the system clipboard unless Secret is true.
func (t *TextField) Copy(cx *core.Scope) bool { return copyTextWidget(t, cx) }

// Cut copies the selected text to the system clipboard and deletes it unless Secret or Readonly is true.
func (t *TextField) Cut(cx *core.Scope) bool { return cutTextWidget(t, cx) }

// Paste reads text from the system clipboard and inserts it into the field.
func (t *TextField) Paste(cx *core.Scope) bool { return pasteFromClipboard(t, cx) }

// PasteText filters and inserts pasted text at the current caret or selection.
func (t *TextField) PasteText(text string) bool { return insertIntoTextWidget(t, text) }

// OpenEditMenu opens the platform touch edit menu (Cut, Copy, Paste, Select All) anchored to this field when backed by AttachInput.
func (t *TextField) OpenEditMenu() { openEditMenuForWidget(t) }

// TextArea is a themed, multi-line text entry widget (for notes, descriptions, or chat)
// that reuses the same native NSGo input bridge, IME composition, undo, clipboard, and on-screen keyboard as TextField.
type TextArea struct {
	// Text is the current committed multi-line text value.
	Text string
	// Placeholder is shown in muted color when Text and any active IME composition are empty.
	Placeholder string
	// MaxLength caps Text in runes; zero or less means unlimited.
	MaxLength int
	// Keyboard hints at the native keyboard type and on-screen keyboard layout.
	Keyboard KeyboardKind
	// Readonly prevents edits while keeping focus, selection, and copy available.
	Readonly bool
	// Disabled prevents focus and editing.
	Disabled bool
	// Filter optionally restricts accepted runes; nil accepts printable runes plus '\n' and '\t'.
	Filter TextFilter
	// Rows controls the intrinsic line count used when Height is 0 (defaults to 4).
	Rows int

	// OnChange is invoked when user input, paste, undo/redo, or the on-screen keyboard modifies Text.
	OnChange func(text string)
	// OnSubmit is invoked on Ctrl/Cmd+Enter or Submit().
	OnSubmit func(text string)
	// OnFocus is invoked when the text area gains focus.
	OnFocus func()
	// OnBlur is invoked when the text area loses focus.
	OnBlur func()

	// TestID optionally sets the TestID on the backing native core.Input when this text area is focused.
	TestID string
	// Variation names a Theme.Styles entry that styles this text area in place of the theme's text_field style.
	Variation string

	Font             core.Font
	Effects          text.TextEffects
	TextColor        core.Color
	PlaceholderColor core.Color
	Background       core.Color
	Border           core.Color
	CornerRadius     float32
	Padding          core.Edges
	FocusOrder       int
	Width            float32
	Height           float32
	MinWidth         float32
	MinHeight        float32
	Flex             float32
	Align            Align
	Hidden           bool
	Nav              NavOverrides
	DrawBackground   func(*core.Drawing, core.Bounds)
	FrameDrawer      FrameDrawer
	NineSlice        *NineSlice
	TextDrawer       TextDrawer

	Transform     Transform
	PointerFilter PointerFilter
	Tooltip       *Tooltip
	TooltipText   string
	Drag          *DragSource
	Drop          *DropTarget

	bounds core.Bounds
	state  textFieldState
}

// Bounds returns the text area's laid-out rectangle.
func (t *TextArea) Bounds() core.Bounds { return t.bounds }

func (t *TextArea) widgetTransform() *Transform { return &t.Transform }

func (t *TextArea) spec() layoutSpec {
	return layoutSpec{
		Width:     t.Width,
		Height:    t.Height,
		MinWidth:  t.MinWidth,
		MinHeight: t.MinHeight,
		Flex:      t.Flex,
		Align:     t.Align,
		Hidden:    t.Hidden,
	}
}

func (t *TextArea) focusable() bool                { return !t.Disabled && !t.Hidden }
func (t *TextArea) focusOrder() int                { return t.FocusOrder }
func (t *TextArea) childWidgets() []Widget         { return nil }
func (t *TextArea) setBounds(r core.Bounds)        { t.bounds = r }
func (t *TextArea) layout(b core.Bounds, _ *Theme) { t.bounds = b }

func (t *TextArea) textFieldState() *textFieldState { return &t.state }
func (t *TextArea) isMultiline() bool               { return true }
func (t *TextArea) isSecret() bool                  { return false }
func (t *TextArea) isReadonly() bool                { return t.Readonly }
func (t *TextArea) isDisabled() bool                { return t.Disabled }
func (t *TextArea) keyboardKind() KeyboardKind      { return t.Keyboard }
func (t *TextArea) placeholderText() string         { return t.Placeholder }
func (t *TextArea) testID() string                  { return t.TestID }
func (t *TextArea) textValue() string               { return t.Text }
func (t *TextArea) setTextValue(s string)           { t.Text = s }
func (t *TextArea) maxRuneLength() int              { return t.MaxLength }
func (t *TextArea) textFilter() TextFilter          { return t.Filter }
func (t *TextArea) attachRoot(r *Root)              { t.state.root = r }
func (t *TextArea) attachedRoot() *Root             { return t.state.root }
func (t *TextArea) styleVariation() string {
	return t.Variation
}
func (t *TextArea) fireChange(s string) {
	if t.OnChange != nil {
		t.OnChange(s)
	}
}
func (t *TextArea) fireSubmit(s string) {
	if t.OnSubmit != nil {
		t.OnSubmit(s)
	}
}
func (t *TextArea) fireFocus() {
	if t.OnFocus != nil {
		t.OnFocus()
	}
}
func (t *TextArea) fireBlur() {
	if t.OnBlur != nil {
		t.OnBlur()
	}
}
func (t *TextArea) syncToBridge() {
	if t.state.root != nil {
		t.state.root.syncInputBridge()
	}
}

func (t *TextArea) measure(theme *Theme) core.Size {
	rows := t.Rows
	if rows <= 0 {
		rows = 4
	}
	return measureTextInputWidget(t, t.Font, t.Padding, rows, theme)
}

func (t *TextArea) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	drawTextInputWidget(d, t, t.bounds, t.Font, t.Effects, t.TextColor, t.PlaceholderColor, t.Background, t.Border, t.CornerRadius, t.Padding, t.DrawBackground, t.FrameDrawer, t.NineSlice, t.TextDrawer, theme, state)
}

func (t *TextArea) placeCaretAt(p core.Point, theme *Theme) {
	placeCaretInTextWidget(t, t.bounds, t.Font, t.Padding, p, theme)
}

// Value returns the text area's current committed text.
func (t *TextArea) Value() string { return t.Text }

// SetText sets the text area's text after applying Filter and MaxLength, without firing OnChange.
func (t *TextArea) SetText(s string) { setTextProgrammatic(t, s) }

// Selection returns the current selection or caret range in rune offsets [start, end].
func (t *TextArea) Selection() (start, end int) { return t.state.ensureSelection(t.Text) }

// SetSelection sets the selection (or caret when start == end) in rune offsets and syncs the native input if focused.
func (t *TextArea) SetSelection(start, end int) { setSelectionRange(t, start, end) }

// SelectAll selects all runes in the text area.
func (t *TextArea) SelectAll() { t.SetSelection(0, utf8.RuneCountInString(t.Text)) }

// Composition returns the active IME composition state.
func (t *TextArea) Composition() core.Composition { return t.state.composition }

// Composing reports whether an input method is currently composing text in the text area.
func (t *TextArea) Composing() bool { return t.state.composition.Composing }

// Insert inserts filtered text at the current caret or replaces the active selection.
func (t *TextArea) Insert(text string) bool { return insertIntoTextWidget(t, text) }

// Backspace deletes the active selection or the rune before the caret.
func (t *TextArea) Backspace() bool { return backspaceInTextWidget(t) }

// Delete deletes the active selection or the rune after the caret.
func (t *TextArea) Delete() bool { return deleteInTextWidget(t) }

// Undo restores the previous text and selection state.
func (t *TextArea) Undo() bool { return undoTextWidget(t) }

// Redo re-applies the last undone edit.
func (t *TextArea) Redo() bool { return redoTextWidget(t) }

// CanUndo reports whether an undo step is available.
func (t *TextArea) CanUndo() bool { return len(t.state.undoStack) > 0 }

// CanRedo reports whether a redo step is available.
func (t *TextArea) CanRedo() bool { return len(t.state.redoStack) > 0 }

// Submit triggers OnSubmit with the current text.
func (t *TextArea) Submit() { t.fireSubmit(t.Text) }

// Copy writes the selected text to the system clipboard.
func (t *TextArea) Copy(cx *core.Scope) bool { return copyTextWidget(t, cx) }

// Cut copies the selected text to the system clipboard and deletes it unless Readonly is true.
func (t *TextArea) Cut(cx *core.Scope) bool { return cutTextWidget(t, cx) }

// Paste reads text from the system clipboard and inserts it into the text area.
func (t *TextArea) Paste(cx *core.Scope) bool { return pasteFromClipboard(t, cx) }

// PasteText filters and inserts pasted text at the current caret or selection.
func (t *TextArea) PasteText(text string) bool { return insertIntoTextWidget(t, text) }

// OpenEditMenu opens the platform touch edit menu anchored to this text area when backed by AttachInput.
func (t *TextArea) OpenEditMenu() { openEditMenuForWidget(t) }

// --- Shared text editing operations ---

func setTextProgrammatic(w textInputWidget, s string) {
	filtered := filterTextRunes(s, w.textFilter(), w.isMultiline(), w.maxRuneLength())
	w.setTextValue(filtered)
	n := utf8.RuneCountInString(filtered)
	st := w.textFieldState()
	st.selStart = n
	st.selEnd = n
	st.selInit = true
	st.selDirty = true
	w.syncToBridge()
}

func setSelectionRange(w textInputWidget, start, end int) {
	n := utf8.RuneCountInString(w.textValue())
	st := w.textFieldState()
	st.selStart = clampInt(start, 0, n)
	st.selEnd = clampInt(end, 0, n)
	st.selInit = true
	st.selDirty = true
	if r := w.attachedRoot(); r != nil && r.inputBridge != nil && r.focused == w && !st.composition.Composing {
		r.inputBridge.syncNativeSelection(w)
		st.selDirty = false
	}
}

func editCaretPosition(oldText, newText string) int {
	oldR := []rune(oldText)
	newR := []rune(newText)
	prefix := 0
	for prefix < len(oldR) && prefix < len(newR) && oldR[prefix] == newR[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(oldR)-prefix && suffix < len(newR)-prefix &&
		oldR[len(oldR)-1-suffix] == newR[len(newR)-1-suffix] {
		suffix++
	}
	return len(newR) - suffix
}

func applyUserEdit(w textInputWidget, newText string, newCaret int) bool {
	if w.isDisabled() || w.isReadonly() {
		return false
	}
	filtered := filterTextRunes(newText, w.textFilter(), w.isMultiline(), w.maxRuneLength())
	old := w.textValue()
	if filtered == old {
		// Even if text did not change, still sync native input if it diverged.
		w.syncToBridge()
		return false
	}
	st := w.textFieldState()
	st.pushUndo(old)
	w.setTextValue(filtered)
	n := utf8.RuneCountInString(filtered)
	caret := clampInt(newCaret, 0, n)
	st.selStart = caret
	st.selEnd = caret
	st.selInit = true
	st.selDirty = true
	w.syncToBridge()
	w.fireChange(filtered)
	return true
}

func applyNativeChange(w textInputWidget, raw string) {
	if w.isDisabled() || w.isReadonly() {
		w.textFieldState().selDirty = true
		w.syncToBridge()
		return
	}
	filtered := filterTextRunes(raw, w.textFilter(), w.isMultiline(), w.maxRuneLength())
	old := w.textValue()
	if filtered == old {
		if filtered != raw {
			// Native input had rejected characters; push back the controlled value and clamped caret.
			w.textFieldState().selDirty = true
			w.syncToBridge()
		}
		return
	}
	st := w.textFieldState()
	st.pushUndo(old)
	w.setTextValue(filtered)
	caret := editCaretPosition(old, filtered)
	st.selStart = caret
	st.selEnd = caret
	st.selInit = true
	// Only push selection back to the native input when filtering/truncation altered the raw string;
	// otherwise let the native input keep its exact caret and report via OnSelectionChange.
	st.selDirty = filtered != raw
	w.syncToBridge()
	w.fireChange(filtered)
}

func insertIntoTextWidget(w textInputWidget, text string) bool {
	if w.isDisabled() || w.isReadonly() || text == "" {
		return false
	}
	filteredInsert := filterTextRunes(text, w.textFilter(), w.isMultiline(), 0)
	if filteredInsert == "" {
		return false
	}
	st := w.textFieldState()
	cur := w.textValue()
	lo, hi := st.orderedSelection(cur)
	runes := []rune(cur)
	ins := []rune(filteredInsert)
	if maxLen := w.maxRuneLength(); maxLen > 0 {
		remaining := maxLen - (len(runes) - (hi - lo))
		if remaining <= 0 {
			return false
		}
		if len(ins) > remaining {
			ins = ins[:remaining]
		}
	}
	next := make([]rune, 0, len(runes)-(hi-lo)+len(ins))
	next = append(next, runes[:lo]...)
	next = append(next, ins...)
	next = append(next, runes[hi:]...)
	return applyUserEdit(w, string(next), lo+len(ins))
}

func backspaceInTextWidget(w textInputWidget) bool {
	if w.isDisabled() || w.isReadonly() {
		return false
	}
	st := w.textFieldState()
	cur := w.textValue()
	lo, hi := st.orderedSelection(cur)
	runes := []rune(cur)
	if lo != hi {
		next := append(runes[:lo:lo], runes[hi:]...)
		return applyUserEdit(w, string(next), lo)
	}
	if lo == 0 {
		return false
	}
	next := append(runes[:lo-1:lo-1], runes[lo:]...)
	return applyUserEdit(w, string(next), lo-1)
}

func deleteInTextWidget(w textInputWidget) bool {
	if w.isDisabled() || w.isReadonly() {
		return false
	}
	st := w.textFieldState()
	cur := w.textValue()
	lo, hi := st.orderedSelection(cur)
	runes := []rune(cur)
	if lo != hi {
		next := append(runes[:lo:lo], runes[hi:]...)
		return applyUserEdit(w, string(next), lo)
	}
	if lo >= len(runes) {
		return false
	}
	next := append(runes[:lo:lo], runes[lo+1:]...)
	return applyUserEdit(w, string(next), lo)
}

func undoTextWidget(w textInputWidget) bool {
	if w.isDisabled() || w.isReadonly() {
		return false
	}
	st := w.textFieldState()
	if len(st.undoStack) == 0 {
		return false
	}
	cur := w.textValue()
	a, b := st.ensureSelection(cur)
	st.redoStack = append(st.redoStack, textEditSnapshot{text: cur, selStart: a, selEnd: b})
	prev := st.undoStack[len(st.undoStack)-1]
	st.undoStack = st.undoStack[:len(st.undoStack)-1]
	w.setTextValue(prev.text)
	st.selStart = prev.selStart
	st.selEnd = prev.selEnd
	st.selInit = true
	st.selDirty = true
	w.syncToBridge()
	w.fireChange(prev.text)
	return true
}

func redoTextWidget(w textInputWidget) bool {
	if w.isDisabled() || w.isReadonly() {
		return false
	}
	st := w.textFieldState()
	if len(st.redoStack) == 0 {
		return false
	}
	cur := w.textValue()
	a, b := st.ensureSelection(cur)
	st.undoStack = append(st.undoStack, textEditSnapshot{text: cur, selStart: a, selEnd: b})
	next := st.redoStack[len(st.redoStack)-1]
	st.redoStack = st.redoStack[:len(st.redoStack)-1]
	w.setTextValue(next.text)
	st.selStart = next.selStart
	st.selEnd = next.selEnd
	st.selInit = true
	st.selDirty = true
	w.syncToBridge()
	w.fireChange(next.text)
	return true
}

func copyTextWidget(w textInputWidget, cx *core.Scope) bool {
	if cx == nil || w.isSecret() {
		return false
	}
	st := w.textFieldState()
	cur := w.textValue()
	lo, hi := st.orderedSelection(cur)
	if lo == hi {
		return false
	}
	runes := []rune(cur)
	cx.SetClipboard(string(runes[lo:hi]))
	return true
}

func cutTextWidget(w textInputWidget, cx *core.Scope) bool {
	if w.isDisabled() || w.isReadonly() || w.isSecret() {
		return false
	}
	st := w.textFieldState()
	cur := w.textValue()
	lo, hi := st.orderedSelection(cur)
	if lo == hi {
		return false
	}
	runes := []rune(cur)
	if cx != nil {
		cx.SetClipboard(string(runes[lo:hi]))
	}
	next := append(runes[:lo:lo], runes[hi:]...)
	return applyUserEdit(w, string(next), lo)
}

func pasteFromClipboard(w textInputWidget, cx *core.Scope) bool {
	if cx == nil || w.isDisabled() || w.isReadonly() {
		return false
	}
	cx.ReadClipboard(func(text string) {
		if text != "" {
			insertIntoTextWidget(w, text)
		}
	})
	return true
}

func handleTextWidgetKeyDown(w textInputWidget, ev core.KeyEvent, cx *core.Scope) bool {
	if w.isDisabled() {
		return false
	}
	key := strings.ToLower(strings.TrimSpace(ev.Key))
	mod := ev.Modifiers.Control || ev.Modifiers.Platform
	if mod {
		switch strings.TrimSpace(keyname.Latin(ev)) {
		case "z":
			if ev.Modifiers.Shift {
				return redoTextWidget(w)
			}
			return undoTextWidget(w)
		case "y":
			return redoTextWidget(w)
		case "a":
			setSelectionRange(w, 0, utf8.RuneCountInString(w.textValue()))
			return true
		case "c":
			if w.isSecret() {
				return true
			}
			return copyTextWidget(w, cx)
		case "x":
			if w.isSecret() {
				return true
			}
			return cutTextWidget(w, cx)
		case "v":
			return pasteFromClipboard(w, cx)
		case "enter", "return":
			if w.isMultiline() {
				w.fireSubmit(w.textValue())
				return true
			}
		}
	}
	st := w.textFieldState()
	cur := w.textValue()
	n := utf8.RuneCountInString(cur)
	a, b := st.ensureSelection(cur)
	switch key {
	case "backspace":
		return backspaceInTextWidget(w)
	case "delete":
		return deleteInTextWidget(w)
	case "left", "arrowleft":
		if ev.Modifiers.Shift {
			setSelectionRange(w, a, clampInt(b-1, 0, n))
		} else if a != b {
			lo, _ := st.orderedSelection(cur)
			setSelectionRange(w, lo, lo)
		} else {
			pos := clampInt(b-1, 0, n)
			setSelectionRange(w, pos, pos)
		}
		return true
	case "right", "arrowright":
		if ev.Modifiers.Shift {
			setSelectionRange(w, a, clampInt(b+1, 0, n))
		} else if a != b {
			_, hi := st.orderedSelection(cur)
			setSelectionRange(w, hi, hi)
		} else {
			pos := clampInt(b+1, 0, n)
			setSelectionRange(w, pos, pos)
		}
		return true
	case "home":
		if ev.Modifiers.Shift {
			setSelectionRange(w, a, 0)
		} else {
			setSelectionRange(w, 0, 0)
		}
		return true
	case "end":
		if ev.Modifiers.Shift {
			setSelectionRange(w, a, n)
		} else {
			setSelectionRange(w, n, n)
		}
		return true
	case "enter", "return":
		if w.isMultiline() {
			return insertIntoTextWidget(w, "\n")
		}
		w.fireSubmit(w.textValue())
		return true
	case "space":
		return insertIntoTextWidget(w, " ")
	}
	if !mod && !ev.Modifiers.Alt && utf8.RuneCountInString(ev.Key) == 1 {
		txt := ev.Key
		if ev.Modifiers.Shift {
			txt = strings.ToUpper(txt)
		}
		return insertIntoTextWidget(w, txt)
	}
	return false
}

// --- Measurement and canvas drawing ---

func resolveTextFieldPadding(pad core.Edges, theme *Theme) (left, right, top, bottom float32) {
	if pad != (core.Edges{}) {
		return float32(pad.Left), float32(pad.Right), float32(pad.Top), float32(pad.Bottom)
	}
	p := max(theme.Padding*0.75, 6)
	return p, p, max(theme.Padding*0.5, 4), max(theme.Padding*0.5, 4)
}

func measureTextInputWidget(w textInputWidget, fontOverride core.Font, pad core.Edges, rows int, theme *Theme) core.Size {
	font := resolveFont(fontOverride, theme.styleFont(StyleTypeTextField, w.styleVariation()), theme.TextScale)
	_, th := measureText("Ag", font, theme)
	padL, padR, padT, padB := resolveTextFieldPadding(pad, theme)
	lineH := max(th, float32(font.Size)*1.3)
	if rows < 1 {
		rows = 1
	}
	prefW := float32(200)
	if rows == 1 {
		if ph := w.placeholderText(); ph != "" {
			pw, _ := measureText(ph, font, theme)
			prefW = max(prefW, pw+padL+padR)
		}
	}
	prefH := max(float32(lineH*float32(rows))+padT+padB, 34)
	return applySizeConstraints(prefW, prefH, w.spec())
}

func displayRunesForWidget(w textInputWidget) (display string, compStart, compEnd int) {
	raw := w.textValue()
	if w.isSecret() {
		raw = strings.Repeat("•", utf8.RuneCountInString(raw))
	}
	st := w.textFieldState()
	comp := st.composition
	if !comp.Composing || comp.Text == "" {
		return raw, -1, -1
	}
	lo, hi := st.orderedSelection(w.textValue())
	runes := []rune(raw)
	lo = clampInt(lo, 0, len(runes))
	hi = clampInt(hi, 0, len(runes))
	compText := comp.Text
	if w.isSecret() {
		compText = strings.Repeat("•", utf8.RuneCountInString(compText))
	}
	compRunes := []rune(compText)
	out := make([]rune, 0, len(runes)-(hi-lo)+len(compRunes))
	out = append(out, runes[:lo]...)
	out = append(out, compRunes...)
	out = append(out, runes[hi:]...)
	return string(out), lo, lo + len(compRunes)
}

func drawTextInputWidget(
	d *core.Drawing,
	w textInputWidget,
	rect core.Bounds,
	fontOverride core.Font,
	effectsOverride text.TextEffects,
	textColorOverride, placeholderColorOverride, bgOverride, borderOverride core.Color,
	cornerRadius float32,
	pad core.Edges,
	drawBg func(*core.Drawing, core.Bounds),
	frame FrameDrawer,
	ns *NineSlice,
	textDrawer TextDrawer,
	theme *Theme,
	state WidgetState,
) {
	bw, bh := float32(rect.Size.Width), float32(rect.Size.Height)
	if bw <= 0 || bh <= 0 {
		return
	}
	x, y := float32(rect.Origin.X), float32(rect.Origin.Y)
	radius := resolveRadius(cornerRadius, theme.CornerRadius)
	style := theme.widgetStyle(StyleTypeTextField, w.styleVariation(), state)

	fill := theme.Track
	if bgOverride != 0 {
		fill = bgOverride
	}
	border := theme.Border
	if borderOverride != 0 {
		border = borderOverride
	}
	textCol := theme.Text
	if state.Disabled {
		textCol = theme.DisabledText
	}
	if style.textColor != 0 {
		textCol = style.textColor
	}
	if textColorOverride != 0 && !state.Disabled {
		textCol = textColorOverride
	}
	placeholderCol := theme.MutedText
	if placeholderColorOverride != 0 {
		placeholderCol = placeholderColorOverride
	}
	switch {
	case state.Disabled:
		fill = theme.Disabled
		placeholderCol = theme.DisabledText
	case state.Focused:
		border = theme.Accent
	case state.Hovered:
		border = theme.AccentHover
	}

	if !drawCustomFrame(d, rect, state, drawBg, frame, ns, nil, nil) {
		var box *StyleBox
		if bgOverride == 0 && borderOverride == 0 {
			box = style.box
		}
		if !drawStyledFrame(d, rect, state, theme, box, nil, theme.FrameDrawer) {
			shape := rectPath(x, y, bw, bh, radius)
			d.SetFillColor(fill).FillPath(shape, core.NonZero)
			if border != 0 && border != core.Transparent && theme.BorderWidth > 0 {
				d.SetStrokeColor(border).SetLineWidth(theme.BorderWidth).StrokePath(shape)
			}
		}
	}

	if state.Focused && !state.Disabled {
		if style.focusBox != nil {
			style.focusBox.drawWithState(d, rect, state, theme)
		} else {
			drawFocusRing(d, rect, radius, theme)
		}
	}

	padL, padR, padT, padB := resolveTextFieldPadding(pad, theme)
	innerX := x + padL
	innerY := y + padT
	innerW := max(0, bw-padL-padR)
	innerH := max(0, bh-padT-padB)
	if innerW <= 0 || innerH <= 0 {
		return
	}

	font := resolveFont(fontOverride, theme.styleFont(StyleTypeTextField, w.styleVariation()), theme.TextScale)
	effects := resolveTextEffects(effectsOverride, theme.TextEffects)
	display, compStart, compEnd := displayRunesForWidget(w)

	d.Save()
	d.ClipPath(rectPath(innerX, innerY, innerW, innerH, 0), core.NonZero)
	textOriginX := innerX + float32(style.offset.X)
	textOriginY := innerY + float32(style.offset.Y)

	if display == "" {
		if ph := w.placeholderText(); ph != "" {
			py := textOriginY + float32(innerH/2)
			baseline := core.BaselineMiddle
			if w.isMultiline() {
				py = textOriginY + float32(float32(font.Size)*0.65)
			}
			drawText(d, textDrawer, theme, TextDrawParams{
				Text:     ph,
				X:        textOriginX,
				Y:        py,
				Font:     font,
				Color:    placeholderCol,
				Effects:  effects,
				Align:    core.TextAlignStart,
				Baseline: baseline,
				Bounds:   rect,
			})
		}
		if state.Focused && !state.Disabled && !w.isReadonly() {
			caretH := min(innerH, max(float32(font.Size)*1.2, 12))
			caretY := textOriginY + float32((innerH-caretH)/2)
			if w.isMultiline() {
				caretY = textOriginY
			}
			d.SetFillColor(theme.Accent).FillRect(textOriginX, caretY, 1.5, caretH)
		}
		d.Restore()
		return
	}

	st := w.textFieldState()
	selLo, selHi := st.orderedSelection(w.textValue())

	if !w.isMultiline() {
		st.scrollX = drawSingleLineText(d, display, compStart, compEnd, selLo, selHi, state.Focused && !state.Disabled, !w.isReadonly(), textOriginX, textOriginY, innerW, innerH, rect, font, textCol, effects, textDrawer, theme)
		st.scrollY = 0
	} else {
		st.scrollX = 0
		st.scrollY = drawMultiLineText(d, display, compStart, compEnd, selLo, selHi, state.Focused && !state.Disabled, !w.isReadonly(), textOriginX, textOriginY, innerW, innerH, rect, font, textCol, effects, textDrawer, theme)
	}

	d.Restore()
}

func drawSingleLineText(
	d *core.Drawing,
	display string,
	compStart, compEnd int,
	selLo, selHi int,
	focused, editable bool,
	innerX, innerY, innerW, innerH float32,
	bounds core.Bounds,
	font core.Font,
	textCol core.Color,
	effects text.TextEffects,
	textDrawer TextDrawer,
	theme *Theme,
) float32 {
	runes := []rune(display)
	caretIdx := selHi
	if compEnd >= 0 {
		caretIdx = compEnd
	}
	caretIdx = clampInt(caretIdx, 0, len(runes))
	caretXRel, _ := measureText(string(runes[:caretIdx]), font, theme)
	totalW, _ := measureText(display, font, theme)

	scrollX := float32(0)
	if totalW > innerW {
		if caretXRel > innerW-4 {
			scrollX = caretXRel - (innerW - 4)
		}
		maxScroll := max(0, totalW-innerW+4)
		if scrollX > maxScroll {
			scrollX = maxScroll
		}
	}

	textX := innerX - scrollX
	textY := innerY + float32(innerH/2)
	caretH := min(innerH, max(float32(font.Size)*1.2, 12))
	caretY := innerY + float32((innerH-caretH)/2)

	// Draw selection highlight behind text (when not composing).
	if focused && compStart < 0 && selLo != selHi {
		lo := clampInt(selLo, 0, len(runes))
		hi := clampInt(selHi, 0, len(runes))
		x0, _ := measureText(string(runes[:lo]), font, theme)
		x1, _ := measureText(string(runes[:hi]), font, theme)
		if x1 > x0 {
			selCol := (theme.Accent & 0xffffff00) | 0x55
			d.SetFillColor(selCol).FillRect(textX+x0, caretY, x1-x0, caretH)
		}
	}

	drawText(d, textDrawer, theme, TextDrawParams{
		Text:     display,
		X:        textX,
		Y:        textY,
		Font:     font,
		Color:    textCol,
		Effects:  effects,
		Align:    core.TextAlignStart,
		Baseline: core.BaselineMiddle,
		Bounds:   bounds,
	})

	// Underline active IME composition in place.
	if compStart >= 0 && compEnd > compStart && compEnd <= len(runes) {
		cx0, _ := measureText(string(runes[:compStart]), font, theme)
		cx1, _ := measureText(string(runes[:compEnd]), font, theme)
		underlineY := textY + float32(float32(font.Size)*0.55)
		p := new(core.Path)
		p.MoveTo(textX+cx0, underlineY).LineTo(textX+cx1, underlineY)
		d.SetStrokeColor(theme.Accent).SetLineWidth(1.5).StrokePath(p)
	}

	// Caret beam.
	if focused && editable && (compStart >= 0 || selLo == selHi) {
		d.SetFillColor(theme.Accent).FillRect(textX+caretXRel, caretY, 1.5, caretH)
	}
	return scrollX
}

type textLineSpan struct {
	text       string
	startRune  int
	endRune    int
	hasNewline bool
}

func splitDisplayLines(display string) []textLineSpan {
	parts := strings.Split(display, "\n")
	lines := make([]textLineSpan, len(parts))
	off := 0
	for i, part := range parts {
		n := utf8.RuneCountInString(part)
		lines[i] = textLineSpan{
			text:       part,
			startRune:  off,
			endRune:    off + n,
			hasNewline: i < len(parts)-1,
		}
		off += n
		if i < len(parts)-1 {
			off++ // '\n'
		}
	}
	return lines
}

func drawMultiLineText(
	d *core.Drawing,
	display string,
	compStart, compEnd int,
	selLo, selHi int,
	focused, editable bool,
	innerX, innerY, innerW, innerH float32,
	bounds core.Bounds,
	font core.Font,
	textCol core.Color,
	effects text.TextEffects,
	textDrawer TextDrawer,
	theme *Theme,
) float32 {
	lines := splitDisplayLines(display)
	lineH := max(float32(font.Size)*1.35, 16)
	caretIdx := selHi
	if compEnd >= 0 {
		caretIdx = compEnd
	}
	caretLine := 0
	for i, ln := range lines {
		if caretIdx >= ln.startRune && caretIdx <= ln.endRune {
			caretLine = i
			break
		}
		if i == len(lines)-1 {
			caretLine = i
		}
	}
	scrollY := float32(0)
	caretBottom := float32(float32(caretLine+1) * lineH)
	if caretBottom > innerH {
		scrollY = caretBottom - innerH
	}

	for i, ln := range lines {
		ly := innerY + float32(float32(i)*lineH) - scrollY
		if ly+lineH < innerY || ly > innerY+innerH {
			continue
		}
		lnRunes := []rune(ln.text)

		// Selection highlight on this line.
		if focused && compStart < 0 && selLo != selHi && selHi > ln.startRune && selLo < ln.endRune {
			lo := clampInt(selLo-ln.startRune, 0, len(lnRunes))
			hi := clampInt(selHi-ln.startRune, 0, len(lnRunes))
			x0, _ := measureText(string(lnRunes[:lo]), font, theme)
			x1, _ := measureText(string(lnRunes[:hi]), font, theme)
			if x1 > x0 {
				selCol := (theme.Accent & 0xffffff00) | 0x55
				d.SetFillColor(selCol).FillRect(innerX+x0, ly, x1-x0, lineH)
			}
		}

		if ln.text != "" {
			drawText(d, textDrawer, theme, TextDrawParams{
				Text:     ln.text,
				X:        innerX,
				Y:        ly + float32(lineH/2),
				Font:     font,
				Color:    textCol,
				Effects:  effects,
				Align:    core.TextAlignStart,
				Baseline: core.BaselineMiddle,
				Bounds:   bounds,
			})
		}

		// Underline active IME composition on this line.
		if compStart >= 0 && compEnd > compStart && compEnd > ln.startRune && compStart < ln.endRune {
			lo := clampInt(compStart-ln.startRune, 0, len(lnRunes))
			hi := clampInt(compEnd-ln.startRune, 0, len(lnRunes))
			cx0, _ := measureText(string(lnRunes[:lo]), font, theme)
			cx1, _ := measureText(string(lnRunes[:hi]), font, theme)
			underlineY := ly + float32(lineH/2) + float32(float32(font.Size)*0.55)
			p := new(core.Path)
			p.MoveTo(innerX+cx0, underlineY).LineTo(innerX+cx1, underlineY)
			d.SetStrokeColor(theme.Accent).SetLineWidth(1.5).StrokePath(p)
		}

		// Caret on this line.
		if focused && editable && i == caretLine && (compStart >= 0 || selLo == selHi) {
			col := clampInt(caretIdx-ln.startRune, 0, len(lnRunes))
			cx, _ := measureText(string(lnRunes[:col]), font, theme)
			d.SetFillColor(theme.Accent).FillRect(innerX+cx, ly+1, 1.5, max(lineH-2, 10))
		}
	}
	return scrollY
}

func placeCaretInTextWidget(w textInputWidget, rect core.Bounds, fontOverride core.Font, pad core.Edges, p core.Point, theme *Theme) {
	th := resolveTheme(theme)
	font := resolveFont(fontOverride, th.styleFont(StyleTypeTextField, w.styleVariation()), th.TextScale)
	padL, _, padT, _ := resolveTextFieldPadding(pad, &th)
	offset := th.widgetStyle(StyleTypeTextField, w.styleVariation(), WidgetState{}).offset
	st := w.textFieldState()
	relX := float32(p.X) - float32(rect.Origin.X) - padL - float32(offset.X) + st.scrollX
	relY := float32(p.Y) - float32(rect.Origin.Y) - padT - float32(offset.Y) + st.scrollY

	display := w.textValue()
	if w.isSecret() {
		display = strings.Repeat("•", utf8.RuneCountInString(display))
	}
	if !w.isMultiline() {
		pos := nearestRuneOffset(display, relX, font, &th)
		setSelectionRange(w, pos, pos)
		return
	}
	lines := splitDisplayLines(display)
	lineH := max(float32(font.Size)*1.35, 16)
	lineIdx := clampInt(int(relY/lineH), 0, len(lines)-1)
	col := nearestRuneOffset(lines[lineIdx].text, relX, font, &th)
	pos := lines[lineIdx].startRune + col
	setSelectionRange(w, pos, pos)
}

func nearestRuneOffset(line string, x float32, font core.Font, theme *Theme) int {
	if x <= 0 || line == "" {
		return 0
	}
	runes := []rune(line)
	prevW := float32(0)
	for i := 1; i <= len(runes); i++ {
		w, _ := measureText(string(runes[:i]), font, theme)
		if x < (prevW+w)/2 {
			return i - 1
		}
		prevW = w
	}
	return len(runes)
}
