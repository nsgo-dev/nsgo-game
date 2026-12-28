package keyname

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestLatin(t *testing.T) {
	for _, tt := range []struct{ name, key, code, want string }{
		{"US", "c", "KeyC", "c"},
		{"uppercase", "C", "KeyC", "c"},
		{"no position", "c", "", "c"},
		{"Dvorak's J at C", "j", "KeyC", "j"},
		{"Russian at C", "с", "KeyC", "c"},
		{"Hebrew at C", "ב", "KeyC", "c"},
		{"Russian on punctuation", "ж", "Semicolon", "ж"},
		{"Russian without a position", "с", "", "с"},
		{"accented Latin", "ç", "KeyC", "ç"},
		{"named key", "Enter", "Enter", "enter"},
		{"empty", "", "KeyC", ""},
	} {
		if got := Latin(core.KeyEvent{Key: tt.key, Code: tt.code}); got != tt.want {
			t.Errorf("%s: Latin(%q at %q) = %q, want %q", tt.name, tt.key, tt.code, got, tt.want)
		}
	}
}

func TestHeld(t *testing.T) {
	for _, tt := range []struct {
		name, typed string
		want        bool
	}{
		{"US", "b", true},
		{"Russian", "и", true},
		{"Dvorak", "x", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			held := false
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				cx.Effect(func() { held = Held(cx, "b") })
				return core.View{}
			}, nsgotest.Environment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, KeyCodeNames: map[string]string{"KeyB": tt.typed}}))
			app.KeyCodeDown("KeyB")
			if held != tt.want {
				t.Errorf("KeyB typing %q held: %v, want %v", tt.typed, held, tt.want)
			}
			app.KeyCodeUp("KeyB")
			if held {
				t.Error("still held after the key came up")
			}
		})
	}
}
