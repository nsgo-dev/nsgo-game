package uiassets_test

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/game/pkg/gameui"
	"github.com/nsgo-dev/game/pkg/gameui/uiassets"
	"github.com/nsgo-dev/game/pkg/resource"
	"github.com/nsgo-dev/nsgo/core"
)

// TestStyleTypesMatch keeps the widget types a theme file may style in step with the ones gameui styles.
func TestStyleTypesMatch(t *testing.T) {
	if got, want := resource.ThemeStyleTypes(), gameui.StyleTypes(); !slices.Equal(got, want) {
		t.Fatalf("resource.ThemeStyleTypes() = %v, gameui.StyleTypes() = %v", got, want)
	}
}

// TestEveryThemeColorApplies sets each theme file color and checks it lands on a gameui.Theme field, so a color added to resource.ThemeColors cannot be silently ignored.
func TestEveryThemeColorApplies(t *testing.T) {
	var th resource.Theme
	n := len(th.Colors.List())
	for i := range n {
		th = resource.Theme{}
		setColor(&th.Colors, i, "#123456")
		got := uiassets.ApplyTheme(&th, gameui.Theme{}, nil)
		if !slices.Contains(themeColors(got), core.RGB(0x123456)) {
			t.Errorf("color %s did not change the theme", th.Colors.List()[i].Name)
		}
	}
}

func themeColors(t gameui.Theme) []core.Color {
	return []core.Color{t.PanelBackground, t.PanelBorder, t.Background, t.Hover, t.Active, t.FocusedBorder, t.Disabled, t.Border, t.Text, t.DisabledText, t.MutedText, t.Accent, t.AccentHover, t.AccentActive, t.Track}
}

func setColor(c *resource.ThemeColors, i int, v string) {
	fields := []*string{&c.PanelBackground, &c.PanelBorder, &c.Background, &c.Hover, &c.Active, &c.FocusedBorder, &c.Disabled, &c.Border, &c.Text, &c.DisabledText, &c.MutedText, &c.Accent, &c.AccentHover, &c.AccentActive, &c.Track}
	*fields[i] = v
}

func TestApplyLabelStyle(t *testing.T) {
	l := &gameui.Label{}
	uiassets.ApplyLabelStyle(&resource.LabelStyle{Size: 20, Weight: "bold", Color: "#ff0000"}, l)
	if l.Font.Size != 20 || l.Font.Weight != core.FontWeightBold || l.Color != core.RGB(0xff0000) {
		t.Fatalf("label = size %v weight %v color %v", l.Font.Size, l.Font.Weight, l.Color)
	}
}
