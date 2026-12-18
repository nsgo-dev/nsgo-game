package editor

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// filledButton draws b on a fill that follows state, such as a selected tool's, under its ghost face's hover and press shades. A button takes a fixed fill through its Style, which is not reactive, so a changing fill belongs to a view around it, which takes the button's place in its parent's layout and its corners.
func filledButton(b ui.Button, fill func() core.Color) core.Node {
	wrap := core.Style{
		CornerRadius: b.Style.CornerRadius,
		FlexGrow:     b.Style.FlexGrow,
		FlexShrink:   b.Style.FlexShrink,
		FlexBasis:    b.Style.FlexBasis,
		Width:        b.Style.Width,
		MinWidth:     b.Style.MinWidth,
		MaxWidth:     b.Style.MaxWidth,
		Margin:       b.Style.Margin,
		AlignSelf:    b.Style.AlignSelf,
	}
	if wrap.CornerRadius == 0 {
		wrap.CornerRadius = ui.RadiusControl
	}
	if b.Flex != 0 {
		wrap.FlexGrow, wrap.FlexShrink = b.Flex, core.Shrink(b.Flex)
		b.Flex = 0
	}
	b.Style.FlexGrow, b.Style.FlexShrink, b.Style.FlexBasis = 0, core.FlexShrink{}, core.Length{}
	b.Style.Width, b.Style.MinWidth, b.Style.MaxWidth = core.Length{}, core.Length{}, core.Length{}
	b.Style.Margin, b.Style.AlignSelf = core.Edges{}, 0
	disabled := b.Disabled
	return core.View{Style: wrap, StyleFunc: func() core.Style {
		c := fill()
		if disabled != nil && disabled() {
			// As the button dims itself while disabled.
			r, g, bl, a := c.Components()
			c = core.RGBA(uint32(r*255+0.5)<<16|uint32(g*255+0.5)<<8|uint32(bl*255+0.5), float32(a*0.4))
		}
		return core.Style{Background: c}
	}, Children: []core.Node{b}}
}
