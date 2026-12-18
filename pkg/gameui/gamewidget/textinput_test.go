package gamewidget_test

import (
	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"testing"
)

func TestNormalizeTextInput(t *testing.T) {
	got := gamewidget.NormalizeTextInput("a\n界b", gamewidget.TextInputOptions{MaxLength: 3, PrintableOnly: true})
	if got != "a界b" {
		t.Fatalf("got %q", got)
	}
}

func TestNormalizeTextInputRemovesAllControlCharactersAndInvalidUTF8(t *testing.T) {
	got := gamewidget.NormalizeTextInput("a\u0085b\x7fc\td\xffe", gamewidget.TextInputOptions{PrintableOnly: true})
	if got != "abcd�e" {
		t.Fatalf("got %q", got)
	}
	if got := gamewidget.NormalizeTextInput("a\tb", gamewidget.TextInputOptions{}); got != "a\tb" {
		t.Fatalf("without PrintableOnly got %q", got)
	}
}
