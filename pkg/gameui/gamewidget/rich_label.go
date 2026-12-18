package gamewidget

import (
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
)

// RichLabel displays rich markup with [link=id]...[/link] spans. It takes focus when it has at least one link, and Root.Activate (Enter, Space or the gamepad accept button) invokes OnLink with the first link's ID; use Activate(index) to report a later link.
type RichLabel struct {
	Markup string
	// Variation names a Theme.Styles entry that styles this rich label in place of the theme's label style.
	Variation     string
	OnLink        func(string)
	Links         []text.RichLink
	Color         core.Color
	Font          core.Font
	Width, Height float32
	Hidden        bool
	FocusOrder    int
	PointerFilter PointerFilter
	Tooltip       *Tooltip
	TooltipText   string
	Drag          *DragSource
	Drop          *DropTarget
	bounds        core.Bounds
}

// Parse updates link spans from Markup.
func (r *RichLabel) Parse() {
	if r != nil {
		r.Links = text.ParseRichLinks(r.Markup)
	}
}

// Activate invokes OnLink for a link index.
func (r *RichLabel) Activate(index int) {
	if r == nil || index < 0 || index >= len(r.Links) || r.OnLink == nil {
		return
	}
	r.OnLink(r.Links[index].ID)
}

// Bounds returns the label's laid-out bounds.
func (r *RichLabel) Bounds() core.Bounds { return r.bounds }
func (r *RichLabel) spec() layoutSpec {
	return layoutSpec{Width: r.Width, Height: r.Height, Hidden: r.Hidden}
}
func (r *RichLabel) measure(theme *Theme) core.Size {
	font := resolveFont(r.Font, theme.styleFont(StyleTypeLabel, r.Variation), theme.TextScale)
	plain := text.ParseRich(r.Markup).PlainText()
	w, h := measureText(plain, font, theme)
	return applySizeConstraints(w, h, r.spec())
}
func (r *RichLabel) layout(bounds core.Bounds, _ *Theme) { r.bounds = bounds }
func (r *RichLabel) setBounds(bounds core.Bounds)        { r.bounds = bounds }
func (r *RichLabel) childWidgets() []Widget              { return nil }
func (r *RichLabel) focusable() bool                     { return !r.Hidden && len(r.Links) > 0 }
func (r *RichLabel) focusOrder() int                     { return r.FocusOrder }
func (r *RichLabel) hitTestPoint(p core.Point) bool      { return r.bounds.Contains(p) }
func (r *RichLabel) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	if r.Hidden || d == nil || r.bounds.Size.Width <= 0 || r.bounds.Size.Height <= 0 {
		return
	}
	wStyle := theme.widgetStyle(StyleTypeLabel, r.Variation, state)
	if wStyle.box != nil {
		wStyle.box.Draw(d, r.bounds)
	}
	if r.Markup == "" {
		return
	}
	font := resolveFont(r.Font, theme.styleFont(StyleTypeLabel, r.Variation), theme.TextScale)
	color := r.Color
	if color == 0 {
		color = wStyle.textColor
	}
	if color == 0 {
		color = theme.Text
	}
	style := text.PlatformStyle{Font: font, Color: color, MaxWidth: float32(r.bounds.Size.Width), Baseline: core.BaselineTop}
	layout := text.LayoutRichPlatform(d, text.ParseRich(r.Markup), style, text.RichOptions{Color: color})
	origin := core.Point{
		X: r.bounds.Origin.X + wStyle.offset.X,
		Y: r.bounds.Origin.Y + wStyle.offset.Y,
	}
	text.DrawRichLayout(d, layout, origin, text.RichOptions{Color: color})
	if state.Focused {
		if wStyle.focusBox != nil {
			wStyle.focusBox.Draw(d, r.bounds)
		} else {
			drawFocusRing(d, r.bounds, theme.CornerRadius, theme)
		}
	}
}
