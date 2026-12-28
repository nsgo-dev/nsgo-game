package gamewidget

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

// On Windows and the web a Russian layout names the key at KeyA "ф", so shortcuts and hex digits fall back to the key's position.
func TestShortcutsAndHexDigitsOnRussianLayout(t *testing.T) {
	field := &TextField{Text: "abc"}
	root := NewRoot(field)
	root.Layout(core.Bounds{Size: core.Size{Width: 300, Height: 60}})
	root.SetFocus(field)
	if !root.OnKeyDown(core.KeyEvent{Key: "ф", Code: "KeyA", Modifiers: core.Modifiers{Control: true}}) {
		t.Fatal("Ctrl with the key at A was not handled")
	}
	root.OnKeyDown(core.KeyEvent{Key: "ф", Code: "KeyA"})
	if field.Text != "ф" {
		t.Errorf("typing over the selection gave %q, want the layout's own letter", field.Text)
	}

	cp := NewColorPicker(core.RGB(0x336699))
	root = NewRoot(cp)
	root.Layout(core.Bounds{Size: core.Size{Width: 300, Height: 400}})
	root.SetFocus(cp)
	root.OnPointerDown(boundsCenter(cp.HexBounds()))
	for range 9 {
		root.OnKeyDown(core.KeyEvent{Key: "backspace"})
	}
	for range 6 {
		root.OnKeyDown(core.KeyEvent{Key: "ф", Code: "KeyA"})
	}
	root.OnKeyDown(core.KeyEvent{Key: "enter"})
	if want := core.RGB(0xaaaaaa); cp.Color != want {
		t.Errorf("hex color = %#08x, want %#08x", cp.Color, want)
	}
}
