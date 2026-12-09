package gamewidget

import (
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"
)

// KeyboardKind hints at the native keyboard requested by a text field.
type KeyboardKind uint8

const (
	// KeyboardText requests the platform's default text keyboard.
	KeyboardText KeyboardKind = iota
	// KeyboardNumber requests a numeric keypad.
	KeyboardNumber
	// KeyboardEmail requests a keyboard laid out for email addresses.
	KeyboardEmail
	// KeyboardURL requests a keyboard laid out for URLs.
	KeyboardURL
	// KeyboardASCII requests a keyboard limited to ASCII characters.
	KeyboardASCII
)

// String returns the canonical YAML and display name of k.
func (k KeyboardKind) String() string {
	switch k {
	case KeyboardNumber:
		return "number"
	case KeyboardEmail:
		return "email"
	case KeyboardURL:
		return "url"
	case KeyboardASCII:
		return "ascii"
	default:
		return "text"
	}
}

// ParseKeyboardKind parses a screen-file keyboard hint ("text", "number", "email", "url", or "ascii").
func ParseKeyboardKind(s string) (KeyboardKind, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "text":
		return KeyboardText, true
	case "number":
		return KeyboardNumber, true
	case "email":
		return KeyboardEmail, true
	case "url":
		return KeyboardURL, true
	case "ascii":
		return KeyboardASCII, true
	default:
		return KeyboardText, false
	}
}

func (k KeyboardKind) nativeKeyboardType() core.KeyboardType {
	switch k {
	case KeyboardNumber:
		return core.KeyboardNumber
	case KeyboardEmail:
		return core.KeyboardEmail
	case KeyboardURL:
		return core.KeyboardURL
	default:
		return core.KeyboardDefault
	}
}

// TextFilter reports whether a rune may be entered into a TextField or TextArea.
type TextFilter func(rune) bool

// FilterPrintable accepts any non-control Unicode rune (excluding Unicode category Cc).
func FilterPrintable(r rune) bool {
	return !unicode.IsControl(r)
}

// FilterASCII accepts printable 7-bit ASCII runes (0x20 through 0x7E).
func FilterASCII(r rune) bool {
	return r >= 0x20 && r <= 0x7E
}

// FilterDigits accepts ASCII decimal digits '0' through '9'.
func FilterDigits(r rune) bool {
	return r >= '0' && r <= '9'
}

// FilterAlphanumeric accepts Unicode letters and decimal digits.
func FilterAlphanumeric(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

// TextInputOptions describes portable validation before a native input bridge applies text.
type TextInputOptions struct {
	// MaxLength limits the text to this many runes; zero or less means no limit.
	MaxLength int
	// PrintableOnly removes control characters (Unicode category Cc, which includes C0, DEL and C1).
	PrintableOnly bool
	// Secret asks the native field to hide the text, as for a password.
	Secret bool
	// Keyboard is the native keyboard hint.
	Keyboard KeyboardKind
}

// NormalizeTextInput replaces invalid UTF-8 with U+FFFD, removes control characters when PrintableOnly is set, and truncates the text to MaxLength runes.
func NormalizeTextInput(text string, options TextInputOptions) string {
	if !utf8.ValidString(text) {
		text = string([]rune(text))
	}
	out := []rune(text)
	write := 0
	for _, r := range out {
		if options.PrintableOnly && unicode.IsControl(r) {
			continue
		}
		out[write] = r
		write++
	}
	out = out[:write]
	if options.MaxLength > 0 && len(out) > options.MaxLength {
		out = out[:options.MaxLength]
	}
	return string(out)
}

var singleLineReplacer = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ")

func filterTextRunes(text string, filter TextFilter, multiline bool, maxLength int) string {
	if !utf8.ValidString(text) {
		text = string([]rune(text))
	}
	if multiline {
		text = strings.ReplaceAll(text, "\r\n", "\n")
		text = strings.ReplaceAll(text, "\r", "\n")
	} else if strings.ContainsAny(text, "\r\n") {
		text = singleLineReplacer.Replace(text)
	}
	out := make([]rune, 0, utf8.RuneCountInString(text))
	for _, r := range text {
		if multiline && r == '\n' {
			if filter == nil || filter('\n') || !unicode.IsControl(' ') && filter(' ') && isPrintableFilter(filter) {
				out = append(out, r)
				continue
			}
		}
		if filter != nil {
			if !filter(r) {
				continue
			}
		} else {
			if unicode.IsControl(r) && !(multiline && (r == '\n' || r == '\t')) {
				continue
			}
		}
		out = append(out, r)
	}
	if maxLength > 0 && len(out) > maxLength {
		out = out[:maxLength]
	}
	return string(out)
}

// isPrintableFilter checks if filter behaves like FilterPrintable (accepts space, rejects NUL/ESC, rejects '\n')
// so a multiline field with Filter: FilterPrintable still permits line breaks.
func isPrintableFilter(filter TextFilter) bool {
	return filter != nil && filter('a') && filter(' ') && !filter(0) && !filter('\n') && filter('日')
}

func runeOffsetToUTF16(s string, runeOff int) int {
	if runeOff <= 0 {
		return 0
	}
	u16 := 0
	i := 0
	for _, r := range s {
		if i >= runeOff {
			break
		}
		r1, r2 := utf16.EncodeRune(r)
		if r1 == unicode.ReplacementChar && r2 == unicode.ReplacementChar {
			u16++
		} else {
			u16 += 2
		}
		i++
	}
	return u16
}

func utf16OffsetToRune(s string, u16Off int) int {
	if u16Off <= 0 {
		return 0
	}
	u16 := 0
	i := 0
	for _, r := range s {
		if u16 >= u16Off {
			break
		}
		r1, r2 := utf16.EncodeRune(r)
		if r1 == unicode.ReplacementChar && r2 == unicode.ReplacementChar {
			u16++
		} else {
			u16 += 2
		}
		i++
	}
	return i
}
