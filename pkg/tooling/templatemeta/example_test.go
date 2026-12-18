package templatemeta_test

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/templatemeta"
)

const manifestYAML = `# yaml-language-server: $schema=https://nsgo.games/schemas/template.v1.json
version: 1
id: puzzle2d
title:
  en: Puzzle
  zh: 解谜
summary:
  en: Slide a spark to light every lamp
genre: puzzle
dimension: 2d
orientation: portrait
players:
  min: 1
  max: 1
inputs: [keyboard, touch]
tags: [puzzle, grid]
`

// ExampleParse reads a template manifest, writes it back unchanged and reports where an invalid value is.
func ExampleParse() {
	m, err := templatemeta.Parse([]byte(manifestYAML))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(m.ID, m.Genre, m.Dimension, m.Orientation)
	fmt.Println(m.TitleFor("zh"), m.TitleFor("ja"))
	fmt.Println("players:", m.Players.Min, m.Players.Max, "inputs:", strings.Join(m.Inputs, ","))

	out, err := templatemeta.Encode(m)
	fmt.Println("round trip unchanged:", err == nil && bytes.Equal(out, []byte(manifestYAML)))

	bad := strings.Replace(manifestYAML, "genre: puzzle", "genre: sports", 1)
	_, err = templatemeta.Parse([]byte(bad))
	if e, ok := loaderr.As(err); ok {
		fmt.Printf("line %d %s: %s\n", e.Line, e.Field, e.Problem)
	}
	// Output:
	// puzzle2d puzzle 2d portrait
	// 解谜 Puzzle
	// players: 1 1 inputs: keyboard,touch
	// round trip unchanged: true
	// line 9 genre: templatemeta: unknown genre "sports"
}
