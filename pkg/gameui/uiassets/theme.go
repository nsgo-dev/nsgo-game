package uiassets

import (
	"maps"

	"github.com/nsgo-dev/game/pkg/gameui"
	"github.com/nsgo-dev/game/pkg/resource"
	"github.com/nsgo-dev/nsgo/core"
)

// ScreenThemes returns a loader for gameui.ScreenBuildOptions.Themes that loads the theme a screen file names from l and applies it over base with ApplyTheme, loading image style boxes through images (nil leaves them out). A nil base is the theme screens draw with when they name none: gameui.DefaultTheme at gameui.DefaultScreenFontSize. The returned theme watches l.Revision and re-applies itself automatically whenever l reloads a file, so an already built screen or Panel.Theme restyles without rebuilding.
func ScreenThemes(l *resource.Library, base *gameui.Theme, images func(path string) (gameui.NineSlice, bool)) func(path string) (*gameui.Theme, error) {
	return func(path string) (*gameui.Theme, error) {
		t, err := l.Theme(path)
		if err != nil {
			return nil, err
		}
		var b gameui.Theme
		if base != nil {
			b = *base
		} else {
			b = gameui.DefaultTheme()
			b.Font.Size = core.Points(gameui.DefaultScreenFontSize)
		}
		th := ApplyTheme(t, b, images).WithReload(l.Revision, func() (gameui.Theme, bool) {
			reloaded, err := l.Theme(path)
			if err != nil {
				return gameui.Theme{}, false
			}
			return ApplyTheme(reloaded, b, images), true
		})
		return &th, nil
	}
}

// ApplyTheme returns base with every field t sets replaced. Fields the file leaves out keep base's values, as do gameui.Theme fields a file cannot hold, such as frame drawers. Each entry of types and variations replaces base's Styles entry of the same name. images loads an image style box's nine-slice frame from its project-relative path, with the insets of the image's import sidecar; a box it cannot load, or every image box when images is nil, is left out, so states that name it fall back as if it were unset. A nil t returns base.
func ApplyTheme(t *resource.Theme, base gameui.Theme, images func(path string) (gameui.NineSlice, bool)) gameui.Theme {
	if t == nil {
		return base
	}
	out := base
	dst := colorFields(&out)
	for _, f := range t.Colors.List() {
		if f.Value == "" {
			continue
		}
		if c, err := core.ParseColor(f.Value); err == nil {
			if p := dst[f.Name]; p != nil {
				*p = c
			}
		}
	}
	if t.Padding != nil {
		out.Padding = *t.Padding
	}
	if t.CornerRadius != nil {
		out.CornerRadius = *t.CornerRadius
	}
	if t.BorderWidth != nil {
		out.BorderWidth = *t.BorderWidth
	}
	if t.FocusWidth != nil {
		out.FocusWidth = *t.FocusWidth
	}
	if f := t.Font; f != nil {
		if f.Family != "" {
			out.Font.Family = f.Family
		}
		if f.Size > 0 {
			out.Font.Size = core.Points(f.Size)
		}
		if w, ok := resource.FontWeight(f.Weight); ok {
			out.Font.Weight = w
		}
		if f.Italic != nil {
			out.Font.Italic = *f.Italic
		}
	}
	if t.Outline != nil {
		out.TextEffects.Outline = *t.Outline
	}
	if t.OutlineColor != "" {
		if c, err := core.ParseColor(t.OutlineColor); err == nil {
			out.TextEffects.OutlineColor = core.SetColor(c)
		}
	}
	if t.Shadow != nil {
		out.TextEffects.Shadow = core.Point{X: core.Points(t.Shadow.X), Y: core.Points(t.Shadow.Y)}
	}
	if t.ShadowColor != "" {
		if c, err := core.ParseColor(t.ShadowColor); err == nil {
			out.TextEffects.ShadowColor = core.SetColor(c)
		}
	}
	if t.ShadowBlur != nil {
		out.TextEffects.ShadowBlur = *t.ShadowBlur
	}
	if t.Underline != nil {
		out.TextEffects.Underline = *t.Underline
	}
	if t.Strike != nil {
		out.TextEffects.Strike = *t.Strike
	}
	applyStyles(t, &out, images)
	return out
}

// colorFields maps each resource.ThemeColors YAML name to its gameui.Theme field in t.
func colorFields(t *gameui.Theme) map[string]*core.Color {
	return map[string]*core.Color{
		"panelBackground": &t.PanelBackground,
		"panelBorder":     &t.PanelBorder,
		"background":      &t.Background,
		"hover":           &t.Hover,
		"active":          &t.Active,
		"focusedBorder":   &t.FocusedBorder,
		"disabled":        &t.Disabled,
		"border":          &t.Border,
		"text":            &t.Text,
		"disabledText":    &t.DisabledText,
		"mutedText":       &t.MutedText,
		"accent":          &t.Accent,
		"accentHover":     &t.AccentHover,
		"accentActive":    &t.AccentActive,
		"track":           &t.Track,
	}
}

// ApplyLabelStyle applies s's font, size, color, and text effects onto l.
// Fields left unset in s preserve l's existing values.
func ApplyLabelStyle(s *resource.LabelStyle, l *gameui.Label) {
	if s == nil || l == nil {
		return
	}
	if s.Font != "" {
		l.Font.Family = s.Font
	}
	if s.Size > 0 {
		l.Font.Size = core.Points(s.Size)
	}
	if w, ok := resource.FontWeight(s.Weight); ok {
		l.Font.Weight = w
	}
	if s.Italic {
		l.Font.Italic = true
	}
	if s.Color != "" {
		if c, err := core.ParseColor(s.Color); err == nil {
			l.Color = c
		}
	}
	fx := s.Effects()
	if fx.Outline > 0 {
		l.Effects.Outline = fx.Outline
	}
	if fx.OutlineColor != 0 {
		l.Effects.OutlineColor = fx.OutlineColor
	}
	if fx.Shadow != (core.Point{}) {
		l.Effects.Shadow = fx.Shadow
	}
	if fx.ShadowColor != 0 {
		l.Effects.ShadowColor = fx.ShadowColor
	}
	if fx.ShadowBlur > 0 {
		l.Effects.ShadowBlur = fx.ShadowBlur
	}
	if fx.Underline {
		l.Effects.Underline = true
	}
	if fx.Strike {
		l.Effects.Strike = true
	}
}

func parsedColor(s string) core.Color {
	if s == "" {
		return 0
	}
	c, err := core.ParseColor(s)
	if err != nil {
		return 0
	}
	return c
}

func orWidth(side *float32, width float32) core.Points {
	if side != nil {
		return core.Points(*side)
	}
	return core.Points(width)
}

func orRadius(corner *float32, radius float32) float32 {
	if corner != nil {
		return *corner
	}
	return radius
}

var styleBoxKinds = map[string]gameui.StyleBoxKind{
	"flat":  gameui.StyleBoxFlat,
	"image": gameui.StyleBoxImage,
	"line":  gameui.StyleBoxLine,
}

// styleBox converts b, loading an image box's frame through images, and reports whether it could.
func styleBox(b resource.StyleBox, images func(string) (gameui.NineSlice, bool)) (*gameui.StyleBox, bool) {
	out := &gameui.StyleBox{Kind: styleBoxKinds[b.Kind]}
	if e := b.Expand; e != nil {
		out.Expand = core.Edges{Top: core.Points(e.Top), Right: core.Points(e.Right), Bottom: core.Points(e.Bottom), Left: core.Points(e.Left)}
	}
	switch out.Kind {
	case gameui.StyleBoxImage:
		if images == nil {
			return nil, false
		}
		ns, ok := images(b.Image)
		if !ok {
			return nil, false
		}
		out.Image = ns
	case gameui.StyleBoxLine:
		out.Color = parsedColor(b.Color)
		out.Thickness = b.Thickness
		out.Vertical = b.Vertical
	default:
		out.Fill = parsedColor(b.Fill)
		if br := b.Border; br != nil {
			out.BorderColor = parsedColor(br.Color)
			out.BorderWidth = core.Edges{Top: orWidth(br.Top, br.Width), Right: orWidth(br.Right, br.Width), Bottom: orWidth(br.Bottom, br.Width), Left: orWidth(br.Left, br.Width)}
		}
		out.Radius = gameui.UniformCorners(b.Radius)
		if c := b.Corners; c != nil {
			out.Radius = gameui.CornerRadii{TopLeft: orRadius(c.TopLeft, b.Radius), TopRight: orRadius(c.TopRight, b.Radius), BottomRight: orRadius(c.BottomRight, b.Radius), BottomLeft: orRadius(c.BottomLeft, b.Radius)}
		}
		if s := b.Shadow; s != nil {
			out.Shadow = gameui.BoxShadow{Color: parsedColor(s.Color), Size: s.Size}
			if s.Offset != nil {
				out.Shadow.Offset = core.Point{X: core.Points(s.Offset.X), Y: core.Points(s.Offset.Y)}
			}
		}
	}
	return out, true
}

func font(f *resource.ThemeFont) core.Font {
	var out core.Font
	if f == nil {
		return out
	}
	out.Family = f.Family
	out.Size = core.Points(f.Size)
	out.Weight, _ = resource.FontWeight(f.Weight)
	out.Italic = f.Italic != nil && *f.Italic
	return out
}

func stateStyle(s *resource.ThemeStateStyle, boxes map[string]*gameui.StyleBox) gameui.StateStyle {
	var out gameui.StateStyle
	if s == nil {
		return out
	}
	out.Box = boxes[s.Box]
	out.TextColor = parsedColor(s.TextColor)
	if s.Offset != nil {
		out.Offset = core.Point{X: core.Points(s.Offset.X), Y: core.Points(s.Offset.Y)}
	}
	return out
}

func widgetStyle(base string, ws resource.WidgetStyle, boxes map[string]*gameui.StyleBox) gameui.WidgetStyle {
	return gameui.WidgetStyle{
		Base:     base,
		Normal:   stateStyle(ws.Normal, boxes),
		Hover:    stateStyle(ws.Hover, boxes),
		Pressed:  stateStyle(ws.Pressed, boxes),
		Disabled: stateStyle(ws.Disabled, boxes),
		Focus:    stateStyle(ws.Focus, boxes),
		Font:     font(ws.Font),
	}
}

// applyStyles writes t's types and variations onto out.Styles, copying out's map first so base's stays unchanged.
func applyStyles(t *resource.Theme, out *gameui.Theme, images func(string) (gameui.NineSlice, bool)) {
	if len(t.Types) == 0 && len(t.Variations) == 0 {
		return
	}
	boxes := make(map[string]*gameui.StyleBox, len(t.StyleBoxes))
	for name, b := range t.StyleBoxes {
		if gb, ok := styleBox(b, images); ok {
			boxes[name] = gb
		}
	}
	styles := make(map[string]gameui.WidgetStyle, len(out.Styles)+len(t.Types)+len(t.Variations))
	maps.Copy(styles, out.Styles)
	for name, ws := range t.Types {
		styles[name] = widgetStyle("", ws, boxes)
	}
	for name, v := range t.Variations {
		styles[name] = widgetStyle(v.Base, v.WidgetStyle, boxes)
	}
	out.Styles = styles
}
