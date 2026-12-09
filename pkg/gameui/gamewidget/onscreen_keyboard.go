package gamewidget

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
)

// OSKLayout selects the key arrangement displayed by OnScreenKeyboard.
type OSKLayout uint8

const (
	// OSKLayoutAuto chooses a layout from the locale and target field's KeyboardKind.
	OSKLayoutAuto OSKLayout = iota
	// OSKLayoutQWERTY displays a standard QWERTY keyboard with a top digit row.
	OSKLayoutQWERTY
	// OSKLayoutAZERTY displays a French AZERTY keyboard with a top digit row.
	OSKLayoutAZERTY
	// OSKLayoutNumeric displays a compact numeric keypad.
	OSKLayoutNumeric
)

// String returns the canonical name of l.
func (l OSKLayout) String() string {
	switch l {
	case OSKLayoutQWERTY:
		return "qwerty"
	case OSKLayoutAZERTY:
		return "azerty"
	case OSKLayoutNumeric:
		return "numeric"
	default:
		return "auto"
	}
}

// OSKLayoutForLocale selects the default on-screen keyboard layout for locale and kind.
// KeyboardNumber always selects OSKLayoutNumeric; French locales ("fr", "fr-FR", "fr-BE", etc.)
// select OSKLayoutAZERTY; all other locales select OSKLayoutQWERTY.
func OSKLayoutForLocale(locale string, kind KeyboardKind) OSKLayout {
	if kind == KeyboardNumber {
		return OSKLayoutNumeric
	}
	norm := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(locale), "_", "-"))
	if norm == "fr" || strings.HasPrefix(norm, "fr-") {
		return OSKLayoutAZERTY
	}
	return OSKLayoutQWERTY
}

// OSKAction identifies a direct on-screen keyboard editing command mapped to gamepad buttons.
type OSKAction uint8

const (
	// OSKActionNone is the zero value.
	OSKActionNone OSKAction = iota
	// OSKActionBackspace deletes the character before the caret (Gamepad West / X / Square).
	OSKActionBackspace
	// OSKActionSpace inserts a space character (Gamepad North / Y / Triangle).
	OSKActionSpace
	// OSKActionShift toggles uppercase / shifted symbols (Gamepad LB / L1 / L3).
	OSKActionShift
	// OSKActionDone confirms entry and closes the keyboard, restoring focus (Gamepad Start / RB).
	OSKActionDone
	// OSKActionCancel closes the keyboard and restores focus (Gamepad East / B / Circle).
	OSKActionCancel
)

type oskKeyDef struct {
	normal  string
	shifted string
}

var (
	qwertyKeys = []oskKeyDef{
		{"1", "!"}, {"2", "@"}, {"3", "#"}, {"4", "$"}, {"5", "%"}, {"6", "^"}, {"7", "&"}, {"8", "*"}, {"9", "("}, {"0", ")"},
		{"q", "Q"}, {"w", "W"}, {"e", "E"}, {"r", "R"}, {"t", "T"}, {"y", "Y"}, {"u", "U"}, {"i", "I"}, {"o", "O"}, {"p", "P"},
		{"a", "A"}, {"s", "S"}, {"d", "D"}, {"f", "F"}, {"g", "G"}, {"h", "H"}, {"j", "J"}, {"k", "K"}, {"l", "L"}, {"-", "_"},
		{"z", "Z"}, {"x", "X"}, {"c", "C"}, {"v", "V"}, {"b", "B"}, {"n", "N"}, {"m", "M"}, {".", ","}, {"/", ":"}, {"@", "?"},
	}
	azertyKeys = []oskKeyDef{
		{"1", "&"}, {"2", "é"}, {"3", "\""}, {"4", "'"}, {"5", "("}, {"6", "-"}, {"7", "è"}, {"8", "_"}, {"9", "ç"}, {"0", "à"},
		{"a", "A"}, {"z", "Z"}, {"e", "E"}, {"r", "R"}, {"t", "T"}, {"y", "Y"}, {"u", "U"}, {"i", "I"}, {"o", "O"}, {"p", "P"},
		{"q", "Q"}, {"s", "S"}, {"d", "D"}, {"f", "F"}, {"g", "G"}, {"h", "H"}, {"j", "J"}, {"k", "K"}, {"l", "L"}, {"m", "M"},
		{"w", "W"}, {"x", "X"}, {"c", "C"}, {"v", "V"}, {"b", "B"}, {"n", "N"}, {",", "?"}, {".", ";"}, {"-", ":"}, {"@", "/"},
	}
	numericKeys = []oskKeyDef{
		{"1", "1"}, {"2", "2"}, {"3", "3"},
		{"4", "4"}, {"5", "5"}, {"6", "6"},
		{"7", "7"}, {"8", "8"}, {"9", "9"},
		{".", "."}, {"0", "0"}, {"-", "-"},
	}
)

// OnScreenKeyboard is a modal gameui key grid for entering text into a TextField or TextArea
// with a gamepad (or pointer/touch) when no hardware keyboard is present.
type OnScreenKeyboard struct {
	// KeyLayout overrides locale-based layout selection when not OSKLayoutAuto.
	KeyLayout OSKLayout
	// Locale optionally overrides the locale used for OSKLayoutAuto (e.g. "fr-FR").
	Locale string
	// Theme styles the keyboard overlay; nil inherits the owning Root's theme or DefaultTheme.
	Theme *Theme
	// SubmitOnDone invokes Target.Submit() in addition to restoring focus when Done is pressed.
	SubmitOnDone bool
	// OnDone is called with the target's text when the user finishes entry with Done.
	OnDone func(text string)
	// OnCancel is called when the user dismisses the keyboard with Cancel/Back.
	OnCancel func()
	// OnClose is called whenever the keyboard closes (committed == true for Done, false for Cancel).
	OnClose func(committed bool)

	// Root and Navigator drive the modal keyboard UI tree.
	Root      *Root
	Navigator *SpatialNavigator

	owner        *Root
	target       textInputWidget
	restoreFocus Widget
	open         bool
	shifted      bool
	activeLayout OSKLayout

	previewLabel *Label
	countLabel   *Label
	keyGrid      *Grid
	keyDefs      []oskKeyDef
	keyButtons   []*Button
	shiftBtn     *Button
	spaceBtn     *Button
	backspaceBtn *Button
	doneBtn      *Button
}

// NewOnScreenKeyboard constructs an OnScreenKeyboard with the given preferred layout and optional theme.
func NewOnScreenKeyboard(layout OSKLayout, theme *Theme) *OnScreenKeyboard {
	return &OnScreenKeyboard{
		KeyLayout: layout,
		Theme:     theme,
	}
}

// IsOpen reports whether the on-screen keyboard layer is currently displayed.
func (k *OnScreenKeyboard) IsOpen() bool {
	return k != nil && k.open && k.target != nil
}

// ActiveLayout returns the concrete layout currently displayed (QWERTY, AZERTY, or Numeric).
func (k *OnScreenKeyboard) ActiveLayout() OSKLayout {
	if k == nil {
		return OSKLayoutQWERTY
	}
	return k.activeLayout
}

// Shifted reports whether Shift mode is currently active.
func (k *OnScreenKeyboard) Shifted() bool {
	return k != nil && k.shifted
}

// Target returns the text widget currently being edited, or nil if closed.
func (k *OnScreenKeyboard) Target() Widget {
	if k == nil || !k.open {
		return nil
	}
	return k.target
}

// FocusedKey returns the label of the currently focused key button on the keyboard, or "".
func (k *OnScreenKeyboard) FocusedKey() string {
	if !k.IsOpen() || k.Root == nil {
		return ""
	}
	if btn, ok := k.Root.Focused().(*Button); ok {
		return btn.Text
	}
	return ""
}

// Open opens the on-screen keyboard targeting field.
func (k *OnScreenKeyboard) Open(field *TextField) {
	if k == nil || field == nil || field.Disabled || field.Readonly {
		return
	}
	k.openTarget(field, field.attachedRoot(), field)
}

// OpenTextArea opens the on-screen keyboard targeting area.
func (k *OnScreenKeyboard) OpenTextArea(area *TextArea) {
	if k == nil || area == nil || area.Disabled || area.Readonly {
		return
	}
	k.openTarget(area, area.attachedRoot(), area)
}

func (k *OnScreenKeyboard) openTarget(target textInputWidget, owner *Root, restore Widget) {
	if k == nil || target == nil || target.isDisabled() || target.isReadonly() {
		return
	}
	k.owner = owner
	k.target = target
	k.restoreFocus = restore
	if k.restoreFocus == nil {
		k.restoreFocus = target
	}
	k.open = true
	k.shifted = false

	locale := k.Locale
	if locale == "" && owner != nil {
		locale = owner.effectiveLocale()
	}
	layout := k.KeyLayout
	if layout == OSKLayoutAuto {
		layout = OSKLayoutForLocale(locale, target.keyboardKind())
	}
	k.activeLayout = layout
	k.rebuildTree()
	if owner != nil {
		owner.syncInputBridge()
	}
}

// Close closes the on-screen keyboard and restores focus on the owning Root.
// When done is true, OnDone (and Target.Submit if SubmitOnDone is set) is invoked; otherwise OnCancel runs.
func (k *OnScreenKeyboard) Close(done bool) {
	if k == nil || !k.open {
		return
	}
	target := k.target
	owner := k.owner
	restore := k.restoreFocus

	k.open = false
	k.target = nil
	k.shifted = false

	if owner != nil {
		if restore != nil {
			owner.SetFocus(restore)
		}
		owner.syncInputBridge()
	}

	if done && target != nil {
		if k.SubmitOnDone {
			target.fireSubmit(target.textValue())
		}
		if k.OnDone != nil {
			k.OnDone(target.textValue())
		}
	} else if !done && k.OnCancel != nil {
		k.OnCancel()
	}
	if k.OnClose != nil {
		k.OnClose(done)
	}
}

func (k *OnScreenKeyboard) resolvedTheme() *Theme {
	if k.Theme != nil {
		return k.Theme
	}
	if k.owner != nil && k.owner.Theme != nil {
		return k.owner.Theme
	}
	return nil
}

func (k *OnScreenKeyboard) rebuildTree() {
	var defs []oskKeyDef
	cols := 10
	initialFocusIdx := 10 // First letter key ('q' on QWERTY, 'a' on AZERTY).
	switch k.activeLayout {
	case OSKLayoutAZERTY:
		defs = azertyKeys
	case OSKLayoutNumeric:
		defs = numericKeys
		cols = 3
		initialFocusIdx = 0
	default:
		defs = qwertyKeys
	}
	k.keyDefs = defs
	k.keyButtons = make([]*Button, len(defs))
	gridChildren := make([]Widget, len(defs))
	for i, def := range defs {
		idx := i
		btn := &Button{
			Text:      def.normal,
			MinWidth:  36,
			MinHeight: 36,
			Height:    38,
			Padding:   core.Edges{Left: 4, Right: 4, Top: 4, Bottom: 4},
			OnClick: func() {
				if !k.IsOpen() {
					return
				}
				ch := k.keyDefs[idx].normal
				if k.shifted {
					ch = k.keyDefs[idx].shifted
				}
				insertIntoTextWidget(k.target, ch)
				k.refreshPreview()
			},
		}
		k.keyButtons[i] = btn
		gridChildren[i] = btn
	}

	gridH := float32(4*38 + 3*6)
	k.keyGrid = &Grid{
		Columns:  cols,
		Spacing:  6,
		Height:   gridH,
		Children: gridChildren,
	}

	k.previewLabel = &Label{
		Height: 28,
		Flex:   1,
	}
	k.countLabel = &Label{
		Height:    28,
		TextAlign: core.TextAlignEnd,
	}
	previewPanel := &Panel{
		Background:   core.RGB(0x0f172a),
		Border:       core.RGB(0x38bdf8),
		CornerRadius: 6,
		Padding:      core.Edges{Left: 10, Right: 10, Top: 4, Bottom: 4},
		Height:       38,
		Child: &HBox{
			Spacing:  8,
			Align:    AlignCenter,
			Children: []Widget{k.previewLabel, k.countLabel},
		},
	}

	k.shiftBtn = &Button{
		Text:   "Shift [LB]",
		Height: 38,
		Flex:   1,
		Hidden: k.activeLayout == OSKLayoutNumeric,
		OnClick: func() {
			k.ToggleShift()
		},
	}
	k.spaceBtn = &Button{
		Text:   "Space [Y]",
		Height: 38,
		Flex:   2,
		Hidden: k.activeLayout == OSKLayoutNumeric,
		OnClick: func() {
			k.HandleOSKAction(OSKActionSpace)
		},
	}
	k.backspaceBtn = &Button{
		Text:   "Del [X]",
		Height: 38,
		Flex:   1.2,
		OnClick: func() {
			k.HandleOSKAction(OSKActionBackspace)
		},
	}
	k.doneBtn = &Button{
		Text:       "Done [Start]",
		Height:     38,
		Flex:       1.3,
		Background: core.RGB(0x0284c7),
		TextColor:  core.RGB(0xffffff),
		OnClick: func() {
			k.Close(true)
		},
	}

	actionsRow := &HBox{
		Spacing:  6,
		Height:   38,
		Children: []Widget{k.shiftBtn, k.spaceBtn, k.backspaceBtn, k.doneBtn},
	}

	hintLabel := &Label{
		Text:      "D-Pad Move  ·  A Select  ·  X Backspace  ·  Y Space  ·  LB Shift  ·  Start Done  ·  B Cancel",
		Color:     core.RGB(0x94a3b8),
		Font:      core.Font{Size: 11},
		TextAlign: core.TextAlignCenter,
		Height:    18,
	}
	if k.activeLayout == OSKLayoutNumeric {
		hintLabel.Text = "D-Pad Move  ·  A Select  ·  X Backspace  ·  Start Done  ·  B Cancel"
	}

	panelW := float32(540)
	if k.activeLayout == OSKLayoutNumeric {
		panelW = 300
	}
	sheet := &Panel{
		Width:        panelW,
		Padding:      core.All(12),
		CornerRadius: 10,
		Child: &VBox{
			Spacing: 8,
			Children: []Widget{
				previewPanel,
				k.keyGrid,
				actionsRow,
				hintLabel,
			},
		},
	}
	backdrop := &Panel{
		Background:   core.RGBA(0x070b14, 0.72),
		Border:       core.Transparent,
		CornerRadius: -1,
		Padding:      core.Edges{Left: 16, Right: 16, Top: 16, Bottom: 16},
		Align:        AlignStretch,
		Child: &VBox{
			Justify:  JustifyEnd,
			Align:    AlignCenter,
			Children: []Widget{sheet},
		},
	}

	k.Root = NewRoot(backdrop)
	k.Root.Theme = k.resolvedTheme()
	if k.owner != nil {
		k.Root.Viewport = k.owner.Viewport
		k.Root.TextScale = k.owner.TextScale
		k.Root.FocusRing = k.owner.FocusRing
	}
	k.Navigator = NewSpatialNavigator(k.Root)
	k.Navigator.OnBack = func() { k.Close(false) }

	k.refreshPreview()
	k.refreshKeyLabels()

	if k.owner != nil && k.owner.bounds.Size.Width > 0 && k.owner.bounds.Size.Height > 0 {
		k.Root.Layout(k.owner.bounds)
	}
	if initialFocusIdx >= 0 && initialFocusIdx < len(k.keyButtons) {
		k.Root.SetFocus(k.keyButtons[initialFocusIdx])
	} else if len(k.keyButtons) > 0 {
		k.Root.SetFocus(k.keyButtons[0])
	}
}

// ToggleShift toggles uppercase/shifted characters on the on-screen keyboard.
func (k *OnScreenKeyboard) ToggleShift() {
	if !k.IsOpen() || k.activeLayout == OSKLayoutNumeric {
		return
	}
	k.shifted = !k.shifted
	k.refreshKeyLabels()
}

func (k *OnScreenKeyboard) refreshKeyLabels() {
	for i, def := range k.keyDefs {
		if k.shifted {
			k.keyButtons[i].Text = def.shifted
		} else {
			k.keyButtons[i].Text = def.normal
		}
	}
	if k.shiftBtn != nil {
		if k.shifted {
			k.shiftBtn.Text = "SHIFT [LB]"
			k.shiftBtn.Background = core.RGB(0x0284c7)
		} else {
			k.shiftBtn.Text = "Shift [LB]"
			k.shiftBtn.Background = 0
		}
	}
}

func (k *OnScreenKeyboard) refreshPreview() {
	if !k.IsOpen() || k.previewLabel == nil {
		return
	}
	raw := k.target.textValue()
	if raw == "" {
		k.previewLabel.Text = k.target.placeholderText()
		k.previewLabel.Color = core.RGB(0x94a3b8)
	} else {
		shown := raw
		if k.target.isSecret() {
			shown = strings.Repeat("•", utf8.RuneCountInString(raw))
		} else {
			shown = strings.ReplaceAll(shown, "\n", " ↵ ")
		}
		k.previewLabel.Text = shown + "|"
		k.previewLabel.Color = core.RGB(0xf8fafc)
	}
	if k.countLabel != nil {
		if maxLen := k.target.maxRuneLength(); maxLen > 0 {
			k.countLabel.Text = fmt.Sprintf("%d/%d", utf8.RuneCountInString(raw), maxLen)
			k.countLabel.Color = core.RGB(0x94a3b8)
		} else {
			k.countLabel.Text = ""
		}
	}
}

// Layout lays out the on-screen keyboard inside bounds when open.
func (k *OnScreenKeyboard) Layout(bounds core.Bounds) {
	if !k.IsOpen() || k.Root == nil {
		return
	}
	k.refreshPreview()
	k.Root.Layout(bounds)
}

// Draw renders the modal on-screen keyboard layer when open.
func (k *OnScreenKeyboard) Draw(d *core.Drawing, bounds core.Bounds) {
	if !k.IsOpen() || k.Root == nil || d == nil {
		return
	}
	k.refreshPreview()
	k.Root.Draw(d, bounds)
}

// HandleOSKAction runs a direct on-screen keyboard editing command (Backspace, Space, Shift, Done, Cancel).
func (k *OnScreenKeyboard) HandleOSKAction(act OSKAction) bool {
	if !k.IsOpen() {
		return false
	}
	switch act {
	case OSKActionBackspace:
		backspaceInTextWidget(k.target)
		k.refreshPreview()
		return true
	case OSKActionSpace:
		insertIntoTextWidget(k.target, " ")
		k.refreshPreview()
		return true
	case OSKActionShift:
		k.ToggleShift()
		return true
	case OSKActionDone:
		k.Close(true)
		return true
	case OSKActionCancel:
		k.Close(false)
		return true
	default:
		return false
	}
}

// HandleGamepadButton maps a W3C standard gamepad button press onto the open on-screen keyboard:
// D-pad moves focus, South activates the focused key, West is Backspace, North is Space,
// LB/LeftStick toggles Shift, Start/RB confirms Done, and East cancels.
func (k *OnScreenKeyboard) HandleGamepadButton(btn gamepad.Button) bool {
	if !k.IsOpen() {
		return false
	}
	switch btn {
	case gamepad.ButtonDPadUp:
		return k.HandleAction(NavUp)
	case gamepad.ButtonDPadDown:
		return k.HandleAction(NavDown)
	case gamepad.ButtonDPadLeft:
		return k.HandleAction(NavLeft)
	case gamepad.ButtonDPadRight:
		return k.HandleAction(NavRight)
	case gamepad.ButtonSouth:
		return k.HandleAction(NavConfirm)
	case gamepad.ButtonEast:
		return k.HandleOSKAction(OSKActionCancel)
	case gamepad.ButtonWest:
		return k.HandleOSKAction(OSKActionBackspace)
	case gamepad.ButtonNorth:
		return k.HandleOSKAction(OSKActionSpace)
	case gamepad.ButtonLB, gamepad.ButtonLeftStick:
		return k.HandleOSKAction(OSKActionShift)
	case gamepad.ButtonStart, gamepad.ButtonRB:
		return k.HandleOSKAction(OSKActionDone)
	default:
		return false
	}
}

// HandleAction dispatches a logical NavAction through the open on-screen keyboard.
func (k *OnScreenKeyboard) HandleAction(action NavAction) bool {
	if !k.IsOpen() || k.Navigator == nil {
		return false
	}
	if action == NavBack {
		k.Close(false)
		return true
	}
	handled := k.Navigator.HandleAction(action)
	if k.IsOpen() {
		k.refreshPreview()
	}
	return handled
}

// StepActions polls logical UI navigation actions while the on-screen keyboard is open.
func (k *OnScreenKeyboard) StepActions(pressed func(NavAction) bool) bool {
	if pressed == nil || !k.IsOpen() {
		return false
	}
	order := [6]NavAction{NavUp, NavDown, NavLeft, NavRight, NavConfirm, NavBack}
	handled := false
	for _, act := range order {
		if !k.IsOpen() {
			break
		}
		if pressed(act) && k.HandleAction(act) {
			handled = true
		}
	}
	return handled
}

// OnKeyDown routes keyboard events to the open on-screen keyboard.
func (k *OnScreenKeyboard) OnKeyDown(ev core.KeyEvent) bool {
	if !k.IsOpen() || k.Root == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(ev.Key)) {
	case "escape", "esc", "back":
		k.Close(false)
		return true
	case "backspace":
		return k.HandleOSKAction(OSKActionBackspace)
	case "up", "arrowup":
		return k.HandleAction(NavUp)
	case "down", "arrowdown":
		return k.HandleAction(NavDown)
	case "left", "arrowleft":
		return k.HandleAction(NavLeft)
	case "right", "arrowright":
		return k.HandleAction(NavRight)
	default:
		return k.Root.OnKeyDown(ev)
	}
}

// OnPointerMove updates hover state inside the open on-screen keyboard and blocks input below it.
func (k *OnScreenKeyboard) OnPointerMove(p core.Point) bool {
	if !k.IsOpen() || k.Root == nil {
		return false
	}
	k.Root.OnPointerMove(p)
	return true
}

// OnPointerDown routes pointer presses inside the open on-screen keyboard and blocks input below it.
func (k *OnScreenKeyboard) OnPointerDown(p core.Point) bool {
	if !k.IsOpen() || k.Root == nil {
		return false
	}
	k.Root.OnPointerDown(p)
	return true
}

// OnPointerUp finishes pointer presses inside the open on-screen keyboard and blocks input below it.
func (k *OnScreenKeyboard) OnPointerUp(p core.Point) bool {
	if !k.IsOpen() || k.Root == nil {
		return false
	}
	k.Root.OnPointerUp(p)
	return true
}

// OnPress routes canvas presses inside the open on-screen keyboard and blocks input below it.
func (k *OnScreenKeyboard) OnPress(ev core.PressEvent) bool {
	if !k.IsOpen() || k.Root == nil {
		return false
	}
	k.Root.OnPress(ev)
	return true
}
