package deck_test

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/cards/deck"
)

func TestCardSetPresentationFields(t *testing.T) {
	data, err := os.ReadFile("testdata/starter.yaml")
	if err != nil {
		t.Fatal(err)
	}
	set, err := deck.ParseCardSet(data)
	if err != nil {
		t.Fatal(err)
	}
	strike := set.Cards[0]
	if strike.Art != "art/strike.png" || strike.Text != "Deal {amount} damage." || strike.Flavor != "card.strike.flavor" {
		t.Fatalf("strike art=%q text=%q flavor=%q", strike.Art, strike.Text, strike.Flavor)
	}
	if want := map[string]string{"artist": "Ada", "faction": "ironclad"}; !maps.Equal(strike.Attrs, want) {
		t.Fatalf("strike attrs=%v, want %v", strike.Attrs, want)
	}
	for i, want := range map[int]string{
		0: "Deal 6 damage.",
		1: "Deal 9 damage.",
		2: "",
		3: "Draw 2 cards. Apply 1 weak. {Exhaust}",
	} {
		card := set.Cards[i]
		got, err := card.FormatText(card.Text)
		if err != nil || got != want {
			t.Errorf("%s FormatText = %q, %v; want %q", card.ID, got, err, want)
		}
	}
}

func TestFormatTextNamesEffectArguments(t *testing.T) {
	card := deck.Definition{ID: "twin", Effects: []deck.Effect{
		{Op: "damage", Args: map[string]any{"amount": 6}},
		{Op: "damage", Args: map[string]any{"amount": 3}},
		{Op: "apply", Args: map[string]any{"stacks": 1.5, "status": "weak", "ranged": true, "statuses": []any{"weak"}}},
	}}
	for text, want := range map[string]string{
		"Deal {amount} then {2.amount}.":      "Deal 6 then 3.",
		"{1.amount}+{2.amount}={amount}":      "6+3=6",
		"Apply {stacks} {3.status}, {ranged}": "Apply 1.5 weak, true",
		"{{literal}} and }}":                  "{literal} and }",
		"card.twin.text":                      "card.twin.text",
	} {
		got, err := card.FormatText(text)
		if err != nil || got != want {
			t.Errorf("FormatText(%q) = %q, %v; want %q", text, got, err, want)
		}
	}
	for text, problem := range map[string]string{
		"Deal {damage}":         "names no effect argument",
		"Deal {4.amount}":       "names no effect argument",
		"Deal {amount, number}": "has a style",
		"Apply {statuses}":      "not a number, string or boolean",
		"Deal {amount":          "unclosed {",
		"Deal {am{ount}":        "unclosed {",
		"Deal amount}":          "unmatched }",
	} {
		if _, err := card.FormatText(text); err == nil || !strings.Contains(err.Error(), problem) {
			t.Errorf("FormatText(%q) error = %v, want one saying %q", text, err, problem)
		}
	}
	args := card.TextArgs()
	if args["amount"] != 6 || args["1.amount"] != 6 || args["2.amount"] != 3 || args["3.status"] != "weak" || args["status"] != "weak" {
		t.Fatalf("TextArgs = %v", args)
	}
}

func TestLoadCardSetFSChecksArt(t *testing.T) {
	const set = "version: 1\ncards:\n  - id: strike\n    art: art/strike.png\n  - id: defend\n    art: ../shared/defend.png\n  - id: bash\n"
	fsys := fstest.MapFS{
		"cards/starter.yaml":     {Data: []byte(set)},
		"cards/art/strike.png":   {Data: []byte("png")},
		"shared/defend.png":      {Data: []byte("png")},
		"cards/art/folder/x.png": {Data: []byte("png")},
	}
	got, err := deck.LoadCardSetFS(fsys, "cards/starter.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"cards/art/strike.png", "shared/defend.png", ""} {
		if p := got.Cards[i].ArtPath("cards/starter.yaml"); p != want {
			t.Errorf("%s ArtPath = %q, want %q", got.Cards[i].ID, p, want)
		}
	}

	for name, art := range map[string]string{
		"missing":   "art/bash.png",
		"directory": "art/folder",
		"outside":   "../../defend.png",
	} {
		t.Run(name, func(t *testing.T) {
			data := []byte("version: 1\ncards:\n  - id: strike\n    art: art/strike.png\n  - id: bash\n    cost: 2\n    art: " + art + "\n")
			fsys := maps.Clone(fsys)
			fsys["cards/bad.yaml"] = &fstest.MapFile{Data: data}
			_, err := deck.LoadCardSetFS(fsys, "cards/bad.yaml")
			loaderrtest.ExpectField(t, err, "cards/bad.yaml", data, "cards[1].art")
			if name == "missing" && !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("err = %v, want one wrapping fs.ErrNotExist", err)
			}
		})
	}

	t.Run("no file", func(t *testing.T) {
		_, err := deck.LoadCardSetFS(fsys, "cards/none.yaml")
		loaderrtest.Expect(t, err, "cards/none.yaml", 0)
	})
	t.Run("invalid set", func(t *testing.T) {
		data := []byte("version: 1\ncards:\n  - id: strike\n    flavour: Hits hard.\n")
		fsys := fstest.MapFS{"set.yaml": {Data: data}}
		_, err := deck.LoadCardSetFS(fsys, "set.yaml")
		loaderrtest.Expect(t, err, "set.yaml", 4)
	})
}
