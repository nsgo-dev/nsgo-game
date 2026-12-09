package gamewidget

import "testing"

func TestAccessibleNodeForScreenNodeUsesLocalizedFallback(t *testing.T) {
	n := ScreenNodeDoc{ID: "save", Type: NodeButton, TextKey: "menu.save"}
	a := AccessibleNodeForScreenNode(n, "Save")
	if a.Role != AccessibleButton || a.Name != "Save" || a.RequiresName() {
		t.Fatalf("unexpected accessibility node: %#v", a)
	}
	n.AccessibleName = "Store progress"
	n.AccessibleDescription = "Writes the current game"
	a = AccessibleNodeForScreenNode(n, "Save")
	if a.Name != "Store progress" || a.Description != "Writes the current game" {
		t.Fatalf("explicit accessibility metadata not preferred: %#v", a)
	}
}

func TestScreenAccessibilityFieldsRoundTrip(t *testing.T) {
	doc, err := ParseScreen([]byte("version: 1\ndesignWidth: 320\ndesignHeight: 180\nnodes:\n  - id: save\n    type: button\n    a11yName: Save\n    a11yDescription: Writes progress\n    a11yHidden: false\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := doc.Nodes[0].AccessibleName; got != "Save" {
		t.Fatalf("name = %q", got)
	}
	encoded, err := EncodeScreen(doc)
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) == "" || !contains(string(encoded), "a11yName: Save") {
		t.Fatalf("encoded screen omitted accessibility metadata:\n%s", encoded)
	}
}

func contains(s, want string) bool {
	for i := 0; i+len(want) <= len(s); i++ {
		if s[i:i+len(want)] == want {
			return true
		}
	}
	return false
}
