package assetcheck

import (
	"github.com/nsgo-dev/game/pkg/gameui/uiassets"
	"maps"
	"slices"

	"github.com/nsgo-dev/game/pkg/gameui"
	"github.com/nsgo-dev/game/pkg/resource"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

// screenTheme loads the theme file at p, which a screen names in theme, checks the images its style boxes name, and returns it applied over the theme screens draw with by default, or nil when the file does not parse. Each file is checked once however many screens name it.
func (c *checker) screenTheme(p, proj string) *gameui.Theme {
	if th, seen := c.screenThemes[p]; seen {
		return th
	}
	c.screenThemes[p] = nil
	data, ok := c.readFile(p)
	if !ok {
		return nil
	}
	t, err := resource.ParseAs[*resource.Theme](data)
	if err != nil {
		c.yamlError(p, data, err)
		return nil
	}
	var root yaml.Node
	hasRoot := yaml.Unmarshal(data, &root) == nil
	lines := yamlLineCount(data)
	for _, name := range slices.Sorted(maps.Keys(t.StyleBoxes)) {
		box := t.StyleBoxes[name]
		if box.Image == "" {
			continue
		}
		line := 0
		if hasRoot {
			line = min(yamlLine(&root, []string{"styleBoxes", name, "image"}), lines)
		}
		c.imageRef(p, line, proj, box.Image, "style box "+name+" image")
	}
	base := gameui.DefaultTheme()
	base.Font.Size = core.Points(gameui.DefaultScreenFontSize)
	// Image boxes stay in the theme, with no picture, so states resolve to them as they do in a game; the contrast check skips them.
	th := uiassets.ApplyTheme(t, base, func(string) (gameui.NineSlice, bool) { return gameui.NineSlice{}, true })
	c.screenThemes[p] = &th
	return &th
}
