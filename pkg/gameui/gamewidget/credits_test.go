package gamewidget

import "testing"

func TestCreditsValid(t *testing.T) {
	if !(Credits{Title: "Game", Version: "1"}).Valid() {
		t.Fatal("title and version should be valid")
	}
	if (Credits{Version: "1"}).Valid() {
		t.Fatal("missing title should be invalid")
	}
	if (Credits{Title: "Game"}).Valid() {
		t.Fatal("missing version should be invalid")
	}
}

func TestCreditsSortedIsStableAndCopies(t *testing.T) {
	c := Credits{Entries: []CreditEntry{{Name: "z"}, {Name: "a", Author: "first"}, {Name: "a", Author: "second"}}}
	got := c.Sorted()
	if got[0].Author != "first" || got[1].Author != "second" || got[2].Name != "z" {
		t.Fatalf("sorted = %+v", got)
	}
	got[0].Name = "changed"
	if c.Entries[1].Name != "a" {
		t.Fatal("Sorted modified the original entries")
	}
}
