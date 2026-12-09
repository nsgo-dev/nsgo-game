package gamewidget

import (
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"
)

const (
	defaultInputOverlayTestID = "gameui-input-overlay"
	defaultInputTestID        = "gameui-text-input"
	keyboardAvoidanceMargin   = float32(12)
)

// nativeInputBridge mounts and synchronizes a hidden native NSGo core.Input over the currently
// focused TextField or TextArea in a Root, providing platform IME, system keyboards, clipboard,
// touch edit menu, and keyboard avoidance.
type nativeInputBridge struct {
	root        *Root
	cx          *core.Scope
	active      *core.Signal[textInputWidget]
	secret      *core.Signal[bool]
	value       *core.Signal[string]
	bounds      *core.Signal[core.Bounds]
	placeholder *core.Signal[string]
	readonly    *core.Signal[bool]
	keyboard    *core.Signal[core.KeyboardType]
	ref         *core.Ref
	kbOffset    float32
}

// AttachInput mounts the hidden native NSGo input layer driven by focused TextField and TextArea
// widgets under r. Include the returned core.Node as a sibling after the game core.Canvas in the
// host view so the native input sits over the focused field's screen box for IME candidate windows,
// the platform virtual keyboard, clipboard shortcuts, and the touch edit menu.
func (r *Root) AttachInput(cx *core.Scope) core.Node {
	if r == nil || cx == nil {
		return nil
	}
	b := r.inputBridge
	if b == nil || b.cx != cx {
		b = &nativeInputBridge{
			root:        r,
			cx:          cx,
			active:      core.NewSignalFunc(cx, textInputWidget(nil), func(a, b textInputWidget) bool { return a == b }),
			secret:      core.NewSignal(cx, false),
			value:       core.NewSignal(cx, ""),
			bounds:      core.NewSignal(cx, core.Bounds{}),
			placeholder: core.NewSignal(cx, ""),
			readonly:    core.NewSignal(cx, false),
			keyboard:    core.NewSignal(cx, core.KeyboardDefault),
			ref:         new(core.Ref),
		}
		r.inputBridge = b
		cx.Effect(func() {
			// React to system virtual keyboard and safe-area changes so keyboard avoidance
			// repositions the native input immediately even before the next canvas Draw.
			_ = cx.Env().KeyboardHeight()
			_ = cx.Env().SafeArea()
			_ = cx.Env().Window()
			r.syncInputBridge()
		})
	}
	r.syncInputBridge()

	return core.View{
		TestID: defaultInputOverlayTestID,
		Style: core.Style{
			Position:      core.Absolute,
			Top:           core.Pt(0),
			Left:          core.Pt(0),
			Right:         core.Pt(0),
			Bottom:        core.Pt(0),
			PointerEvents: core.PointerEventsNone,
		},
		Children: []core.Node{
			core.Dynamic(func(sub *core.Scope) core.Node {
				field := b.active.Get()
				if field == nil {
					return nil
				}
				masked := b.secret.Get()
				field.attachRoot(r)
				tid := field.testID()
				if tid == "" {
					tid = defaultInputTestID
				}
				submitBehavior := core.SubmitBehaviorSubmit
				returnKey := core.ReturnKeyDone
				if field.isMultiline() {
					submitBehavior = core.SubmitBehaviorNewline
					returnKey = core.ReturnKeyDefault
				}
				b.ref = new(core.Ref)

				// Field-scoped shortcuts active while this field holds native focus.
				sub.OnKeyWith("mod+z", core.KeyOptions{When: core.KeyAlways}, func() {
					undoTextWidget(field)
				})
				sub.OnKeyWith("mod+shift+z", core.KeyOptions{When: core.KeyAlways}, func() {
					redoTextWidget(field)
				})
				sub.OnKeyWith("ctrl+y", core.KeyOptions{When: core.KeyAlways}, func() {
					redoTextWidget(field)
				})
				sub.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, func() {
					r.DismissKeyboard()
				})

				return core.Input{
					TestID:          tid,
					Ref:             b.ref,
					Value:           b.value.Get,
					PlaceholderFunc: b.placeholder.Get,
					Masked:          masked,
					ReadonlyFunc:    b.readonly.Get,
					KeyboardTypeFunc: func() core.KeyboardType {
						return b.keyboard.Get()
					},
					Multiline:      field.isMultiline(),
					AutoFocus:      true,
					HideCaret:      true,
					SubmitBehavior: submitBehavior,
					ReturnKeyType:  returnKey,
					PasteBehavior:  core.PasteReport,
					StyleFunc: func() core.Style {
						rect := b.bounds.Get()
						return core.Style{
							Position:         core.Absolute,
							Left:             core.Pt(rect.Origin.X),
							Top:              core.Pt(rect.Origin.Y),
							Width:            core.Pt(max(rect.Size.Width, 1)),
							Height:           core.Pt(max(rect.Size.Height, 1)),
							Opacity:          core.Alpha(0),
							Color:            core.Transparent,
							Background:       core.Transparent,
							PlaceholderColor: core.Transparent,
							SelectionColor:   core.Transparent,
							PointerEvents:    core.PointerEventsNone,
						}
					},
					OnChange: func(text string) {
						applyNativeChange(field, text)
					},
					OnCompositionChange: func(comp core.Composition) {
						st := field.textFieldState()
						st.composition = comp
					},
					OnSelectionChange: func(rng core.TextRange) {
						st := field.textFieldState()
						cur := field.textValue()
						st.selStart = utf16OffsetToRune(cur, rng.Start)
						st.selEnd = utf16OffsetToRune(cur, rng.End)
						st.selInit = true
						st.selDirty = false
					},
					OnPaste: func(ev core.PasteEvent) {
						if ev.Text != "" {
							insertIntoTextWidget(field, ev.Text)
						}
					},
					OnEditAction: func(act core.EditAction) {
						switch act {
						case core.EditCut:
							cutTextWidget(field, b.cx)
						case core.EditCopy:
							copyTextWidget(field, b.cx)
						case core.EditSelectAll:
							setSelectionRange(field, 0, utf8.RuneCountInString(field.textValue()))
						}
					},
					OnSubmit: func(_ string) {
						field.fireSubmit(field.textValue())
					},
					OnFocus: func() {
						st := field.textFieldState()
						if st.selDirty && !st.composition.Composing {
							b.syncNativeSelection(field)
							st.selDirty = false
						}
					},
					OnBlur: func() {
						st := field.textFieldState()
						st.composition = core.Composition{}
					},
				}
			}),
		},
	}
}

func (b *nativeInputBridge) syncNativeSelection(field textInputWidget) {
	if b == nil || b.ref == nil || field == nil {
		return
	}
	st := field.textFieldState()
	cur := field.textValue()
	a, c := st.ensureSelection(cur)
	b.ref.SetSelection(runeOffsetToUTF16(cur, a), runeOffsetToUTF16(cur, c))
}

func (r *Root) hasFocusedTextInput() bool {
	if r == nil || !r.hasFocus || r.focused == nil {
		return false
	}
	tf, ok := r.focused.(textInputWidget)
	return ok && !tf.isDisabled()
}

func (r *Root) activeNativeTextInput() textInputWidget {
	if r == nil || !r.hasFocus || r.focused == nil || r.oskOpen() || r.shouldOpenOnScreenKeyboard() {
		return nil
	}
	tf, ok := r.focused.(textInputWidget)
	if !ok || tf.isDisabled() {
		return nil
	}
	return tf
}

func (r *Root) syncInputBridge() {
	if r == nil {
		return
	}
	active := r.activeNativeTextInput()
	if active != nil {
		active.attachRoot(r)
	}

	b := r.inputBridge
	if b == nil {
		return
	}
	b.kbOffset = r.computeKeyboardOffset(active)

	update := func() {
		prev := core.Untracked(b.cx, b.active.Get)
		if active == nil {
			if prev != nil {
				b.active.Set(nil)
				b.secret.Set(false)
				b.bounds.Set(core.Bounds{})
			}
			return
		}
		b.active.Set(active)
		b.secret.Set(active.isSecret())
		b.value.Set(active.textValue())
		b.placeholder.Set(active.placeholderText())
		b.readonly.Set(active.isReadonly())
		b.keyboard.Set(active.keyboardKind().nativeKeyboardType())
		b.bounds.Set(r.FieldWindowBounds(active))
		st := active.textFieldState()
		if prev == active && b.ref != nil && st.selDirty && !st.composition.Composing {
			b.syncNativeSelection(active)
			st.selDirty = false
		}
	}
	if b.cx != nil {
		b.cx.Batch(update)
	} else {
		update()
	}
}

func (r *Root) focusNativeInput() {
	if r == nil || r.inputBridge == nil {
		return
	}
	r.syncInputBridge()
	if r.inputBridge.ref != nil {
		r.inputBridge.ref.Focus()
	}
}

// DismissKeyboard blurs the backing native text input, asks the platform to dismiss any open
// software keyboard, and closes the on-screen keyboard if it is open.
func (r *Root) DismissKeyboard() {
	if r == nil {
		return
	}
	if r.OnScreenKeyboard != nil && r.OnScreenKeyboard.IsOpen() {
		r.OnScreenKeyboard.Close(false)
	}
	if r.inputBridge != nil {
		if r.inputBridge.ref != nil {
			r.inputBridge.ref.CloseEditMenu()
			r.inputBridge.ref.Blur()
		}
		if r.inputBridge.cx != nil {
			r.inputBridge.cx.DismissKeyboard()
		}
	}
}

// KeyboardHeight returns the platform software keyboard height reported by NSGo's Env,
// or 0 when no input bridge is attached or no system keyboard is visible.
func (r *Root) KeyboardHeight() core.Points {
	if r == nil || r.inputBridge == nil || r.inputBridge.cx == nil {
		return 0
	}
	return core.Untracked(r.inputBridge.cx, r.inputBridge.cx.Env().KeyboardHeight)
}

// KeyboardOffset returns the vertical upward shift in window points currently applied to keep
// the focused text field above the platform software keyboard.
func (r *Root) KeyboardOffset() core.Points {
	if r == nil {
		return 0
	}
	return core.Points(r.computeKeyboardOffset(r.activeNativeTextInput()))
}

// IMEBounds returns the window-space bounds of the currently focused text field (after viewport
// mapping and keyboard avoidance), which is where the platform IME candidate window anchors.
func (r *Root) IMEBounds() (core.Bounds, bool) {
	if r == nil || !r.hasFocus || r.focused == nil {
		return core.Bounds{}, false
	}
	tf, ok := r.focused.(textInputWidget)
	if !ok || tf.isDisabled() {
		return core.Bounds{}, false
	}
	return r.FieldWindowBounds(tf), true
}

// FieldWindowBounds maps widget w's laid-out rectangle into physical window coordinates,
// including Viewport scaling, Root.Bounds().Origin, and active keyboard avoidance offset.
func (r *Root) FieldWindowBounds(w Widget) core.Bounds {
	if r == nil || w == nil {
		return core.Bounds{}
	}
	raw := r.widgetUnshiftedWindowBounds(w)
	shift := r.computeKeyboardOffset(r.activeNativeTextInput())
	raw.Origin.Y -= core.Points(shift)
	return raw
}

func (r *Root) widgetUnshiftedWindowBounds(w Widget) core.Bounds {
	if r == nil || w == nil {
		return core.Bounds{}
	}
	b := w.Bounds()
	if r.Viewport != nil {
		sx, sy := r.Viewport.ScaleXY()
		if sx > 0 && sy > 0 {
			orig := r.Viewport.VirtualToWindow(b.Origin)
			return core.Bounds{
				Origin: core.Point{
					X: r.bounds.Origin.X + orig.X,
					Y: r.bounds.Origin.Y + orig.Y,
				},
				Size: core.Size{
					Width:  core.Points(float32(b.Size.Width) * sx),
					Height: core.Points(float32(b.Size.Height) * sy),
				},
			}
		}
	}
	return core.Bounds{
		Origin: core.Point{
			X: r.bounds.Origin.X + b.Origin.X,
			Y: r.bounds.Origin.Y + b.Origin.Y,
		},
		Size: b.Size,
	}
}

func (r *Root) computeKeyboardOffset(active textInputWidget) float32 {
	if r == nil || active == nil || r.inputBridge == nil || r.inputBridge.cx == nil {
		return 0
	}
	kbH := float32(core.Untracked(r.inputBridge.cx, r.inputBridge.cx.Env().KeyboardHeight))
	if kbH <= 0 {
		return 0
	}
	winH := float32(core.Untracked(r.inputBridge.cx, r.inputBridge.cx.Env().Window).Height)
	if winH <= 0 {
		winH = float32(r.bounds.Origin.Y + r.bounds.Size.Height)
	}
	if winH <= 0 {
		return 0
	}
	safe := core.Untracked(r.inputBridge.cx, r.inputBridge.cx.Env().SafeArea)
	topSafe := float32(safe.Top)
	rect := r.widgetUnshiftedWindowBounds(active)
	if rect.Size.Height <= 0 {
		return 0
	}
	fieldTop := float32(rect.Origin.Y)
	fieldBottom := fieldTop + float32(rect.Size.Height)
	visibleBottom := winH - kbH - keyboardAvoidanceMargin
	if visibleBottom < topSafe+float32(rect.Size.Height) {
		visibleBottom = winH - kbH
	}
	if fieldBottom <= visibleBottom {
		return 0
	}
	shift := fieldBottom - visibleBottom
	maxShift := max(0, fieldTop-topSafe)
	if shift > maxShift {
		shift = maxShift
	}
	return max(0, shift)
}

func openEditMenuForWidget(w textInputWidget) {
	if w == nil || w.isDisabled() {
		return
	}
	r := w.attachedRoot()
	if r == nil || r.inputBridge == nil || r.inputBridge.ref == nil || r.focused != w {
		return
	}
	st := w.textFieldState()
	cur := w.textValue()
	lo, hi := st.orderedSelection(cur)
	var actions core.EditAction
	if lo != hi && !w.isSecret() {
		actions |= core.EditCopy
		if !w.isReadonly() {
			actions |= core.EditCut
		}
	}
	if !w.isReadonly() {
		actions |= core.EditPaste
	}
	if cur != "" {
		actions |= core.EditSelectAll
	}
	if actions == 0 {
		return
	}
	r.inputBridge.ref.OpenEditMenu(r.FieldWindowBounds(w), actions)
}

// Clipboard returns the scope attached via AttachInput, or nil.
func (r *Root) inputScope() *core.Scope {
	if r == nil || r.inputBridge == nil {
		return nil
	}
	return r.inputBridge.cx
}
