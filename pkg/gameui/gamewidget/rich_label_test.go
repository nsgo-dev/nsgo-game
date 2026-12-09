package gamewidget

import (
	"strings"
	"testing"
)

func TestRichLabelActivate(t *testing.T) {
	var got string
	r := RichLabel{Markup: "[link=a]A[/link]", OnLink: func(id string) { got = id }}
	r.Parse()
	r.Activate(0)
	if got != "a" {
		t.Fatal(got)
	}
}

func TestRichLabelScreenNodeBuildsAndActivatesLink(t *testing.T) {
	doc, err := ParseScreen([]byte("version: 1\ndesignWidth: 320\ndesignHeight: 180\nnodes:\n  - id: lore\n    type: rich_label\n    width: 240\n    height: 32\n    textKey: lore.entry\n"))
	if err != nil {
		t.Fatal(err)
	}
	var got string
	built, err := BuildScreen(doc, ScreenBuildOptions{
		OnLink: map[string]func(string){"lore": func(id string) { got = id }},
		Text:   func(string) string { return "See [link=codex.burn]Burn[/link]" },
	})
	if err != nil {
		t.Fatal(err)
	}
	label, ok := built.Widget("lore").(*RichLabel)
	if !ok || len(label.Links) != 1 {
		t.Fatalf("widget = %T, links = %+v", built.Widget("lore"), label.Links)
	}
	if !built.Root.SetFocus(label) || !built.Root.Activate() || got != "codex.burn" {
		t.Fatalf("focus activation got %q", got)
	}
}

func TestRichLabelScreenNodeRelocalizesAndValidates(t *testing.T) {
	const src = "version: 1\ndesignWidth: 320\ndesignHeight: 180\nnodes:\n  - id: lore\n    type: rich_label\n    textKey: lore.entry\n    fontSize: 14\n    textColor: \"#ffffff\"\n    focusOrder: 1\n  - id: play\n    type: button\n    textKey: play\n"
	doc, err := ParseScreen([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	built, err := BuildScreen(doc, ScreenBuildOptions{Text: func(string) string { return "plain" }})
	if err != nil {
		t.Fatal(err)
	}
	label := built.Widget("lore").(*RichLabel)
	if len(label.Links) != 0 || label.focusable() {
		t.Fatalf("plain markup: links = %+v, focusable = %v", label.Links, label.focusable())
	}
	built.SetTextLookup(func(string) string { return "[link=a]A[/link] and [link=b]B[/link]" })
	if len(label.Links) != 2 || label.Links[1].ID != "b" || !label.focusable() {
		t.Fatalf("relocalized links = %+v", label.Links)
	}

	if _, err := BuildScreen(doc, ScreenBuildOptions{OnLink: map[string]func(string){"play": func(string) {}}}); err == nil || !strings.Contains(err.Error(), "does not accept link callbacks") {
		t.Fatalf("OnLink on a button: err = %v", err)
	}
	if _, err := ParseScreen([]byte(strings.Replace(src, "    fontSize: 14\n", "    outline: 2\n", 1))); err == nil || !strings.Contains(err.Error(), "outline") {
		t.Fatalf("outline on rich_label: err = %v", err)
	}
}
