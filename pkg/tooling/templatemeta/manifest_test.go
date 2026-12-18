package templatemeta_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/templatemeta"
)

const canonical = `# yaml-language-server: $schema=https://nsgo.games/schemas/template.v1.json
version: 1
id: puzzle2d
title:
  en: Puzzle
  zh: 解谜
summary:
  en: 'A 2D grid puzzle: slide a spark to light every lamp'
genre: puzzle
dimension: 2d
orientation: portrait
players:
  min: 1
  max: 1
  local: true
inputs: [keyboard, touch]
platforms: [desktop, web, mobile]
controls:
  en: Arrow keys or swipes.
tags: [puzzle, grid]
`

func TestManifestRoundTripsByteForByte(t *testing.T) {
	m, err := templatemeta.Parse([]byte(canonical))
	if err != nil {
		t.Fatal(err)
	}
	if m.TitleFor("zh") != "解谜" || m.TitleFor("zh-CN") != "解谜" || m.TitleFor("ja") != "Puzzle" || m.SummaryFor("zh") != m.Summary["en"] || m.ControlsFor("en") != "Arrow keys or swipes." || m.Players.Max != 1 || m.Dimension != "2d" {
		t.Fatalf("parsed %+v", m)
	}
	out, err := templatemeta.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, []byte(canonical)) {
		t.Fatalf("Encode changed the canonical manifest:\n%s", out)
	}
}

func TestManifestRefusesInvalidFieldsWithTheirLine(t *testing.T) {
	cases := []struct {
		name, old, new, field string
		line                  int
	}{
		{"unknown field", "tags: [puzzle, grid]\n", "tags: [puzzle, grid]\nauthor: someone\n", "", 21},
		{"genre outside the enum", "genre: puzzle\n", "genre: sandbox\n", "genre", 9},
		{"missing en title", "  en: Puzzle\n", "", "title.en", 4},
		{"unknown input", "inputs: [keyboard, touch]\n", "inputs: [keyboard, wheel]\n", "inputs[1]", 16},
		{"invalid compatible pack", "tags: [puzzle, grid]\n", "tags: [puzzle, grid]\ncompatiblePacks: [BadName]\n", "compatiblePacks[0]", 21},
		{"duplicate compatible pack", "tags: [puzzle, grid]\n", "tags: [puzzle, grid]\ncompatiblePacks: [cc0-adventurers, cc0-adventurers]\n", "compatiblePacks[1]", 21},
		{"max below min", "  max: 1\n", "  max: 0\n", "players.max", 14},
		{"wrong version", "version: 1\n", "version: 2\n", "version", 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src := strings.Replace(canonical, c.old, c.new, 1)
			_, err := templatemeta.Parse([]byte(src))
			e, ok := loaderr.As(err)
			if !ok {
				t.Fatalf("Parse error %v is not a *loaderr.Error", err)
			}
			if e.Line != c.line || (c.field != "" && e.Field != c.field) {
				t.Fatalf("error at line %d field %q, want line %d field %q: %v", e.Line, e.Field, c.line, c.field, err)
			}
		})
	}
}

func TestEncodeRefusesAnInvalidManifest(t *testing.T) {
	m, err := templatemeta.Parse([]byte(canonical))
	if err != nil {
		t.Fatal(err)
	}
	m.Orientation = "sideways"
	if _, err := templatemeta.Encode(m); err == nil || !strings.Contains(err.Error(), "orientation") {
		t.Fatalf("Encode error = %v, want one naming orientation", err)
	}
}

func TestLocalizedBCP47Matching(t *testing.T) {
	m := templatemeta.Manifest{
		Title: map[string]string{
			"en":      "Puzzle",
			"zh":      "解谜",
			"zh-Hant": "解謎",
			"zh-TW":   "台灣解謎",
			"ja":      "   ",
		},
		Summary: map[string]string{
			"en":    "Grid puzzle",
			"pt-BR": "Quebra-cabeça",
		},
		Controls: map[string]string{
			"en":    "Arrow keys.",
			"zh-CN": "方向键。",
		},
	}
	cases := []struct {
		got, want string
	}{
		{m.TitleFor("zh-TW"), "台灣解謎"},
		{m.TitleFor("zh-tw"), "台灣解謎"},
		{m.TitleFor("zh_TW"), "台灣解謎"},
		{m.TitleFor("zh-Hant-HK"), "解謎"},
		{m.TitleFor("zh-Hans-CN"), "解谜"},
		{m.TitleFor("ja"), "Puzzle"},
		{m.TitleFor("fr-FR"), "Puzzle"},
		{m.SummaryFor("pt_br"), "Quebra-cabeça"},
		{m.ControlsFor("zh-cn"), "方向键。"},
		{m.ControlsFor("zh"), "Arrow keys."},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
}
