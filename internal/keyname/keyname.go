// Package keyname names the letter keys a view handles itself by the Latin letter core.Scope.OnKey would match them by, whatever script the keyboard layout types.
package keyname

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"
)

// Latin returns ev's key name in lowercase, with a letter of another script, such as Cyrillic or Hebrew, replaced by the US keyboard's letter at the key's position. A Latin layout's own letter stays, so AZERTY's A is "a" wherever the key is.
func Latin(ev core.KeyEvent) string {
	key := strings.ToLower(ev.Key)
	if letter, ok := strings.CutPrefix(ev.Code, "Key"); ok && len(letter) == 1 && nonLatin(key) {
		return strings.ToLower(letter)
	}
	return key
}

// Held reports whether the key of letter, a lowercase Latin one, is held on cx's window, as Latin names it. It is a tracked read, as core.KeyHeld is.
func Held(cx *core.Scope, letter string) bool {
	if core.KeyHeld(cx, letter) {
		return true
	}
	return core.KeyCodeHeld(cx, "Key"+strings.ToUpper(letter)) && slices.ContainsFunc(core.KeysDown(cx), nonLatin)
}

func nonLatin(key string) bool {
	r, _ := utf8.DecodeRuneInString(key)
	return r >= utf8.RuneSelf && r != utf8.RuneError && !unicode.In(r, unicode.Latin, unicode.Common, unicode.Inherited)
}
