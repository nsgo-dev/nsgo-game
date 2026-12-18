package theme_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
)

// ContrastRatio measures a foreground over its background against the WCAG 2.2 ratio the editor's palettes are designed to meet.
func ExampleContrastRatio() {
	p := theme.Dark()
	fmt.Printf("%.2f\n", theme.ContrastRatio(p.TextSecondary, p.Bg))
	// Output: 13.77
}
