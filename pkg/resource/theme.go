package resource

import (
	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
)

// Theme is a UI theme for gameui: colors, spacing and font. Every field is optional; Apply overrides only the fields a file sets, so a theme file can restyle a few colors of gameui.DefaultTheme.
type Theme struct {
	Header `yaml:",inline"`
	// Name is an optional human-readable name.
	Name string `yaml:"name,omitempty"`
	// Colors holds the theme's CSS colors, each parsed with core.ParseColor.
	Colors ThemeColors `yaml:"colors,omitempty"`
	// Padding is the default inner padding in points.
	Padding *float32 `yaml:"padding,omitempty"`
	// CornerRadius is the default corner radius in points.
	CornerRadius *float32 `yaml:"cornerRadius,omitempty"`
	// BorderWidth is the widget border stroke width in points.
	BorderWidth *float32 `yaml:"borderWidth,omitempty"`
	// FocusWidth is the focus outline stroke width in points.
	FocusWidth *float32 `yaml:"focusWidth,omitempty"`
	// Font is the default font of text-bearing widgets.
	Font *ThemeFont `yaml:"font,omitempty"`
	// Outline is the default text outline width in points.
	Outline *float32 `yaml:"outline,omitempty"`
	// OutlineColor is the default text outline CSS color.
	OutlineColor string `yaml:"outlineColor,omitempty"`
	// Shadow is the default text drop shadow offset in points.
	Shadow *TextOffset `yaml:"shadow,omitempty"`
	// ShadowColor is the default text drop shadow CSS color.
	ShadowColor string `yaml:"shadowColor,omitempty"`
	// ShadowBlur is the default text drop shadow blur radius in points (platform text only).
	ShadowBlur *float32 `yaml:"shadowBlur,omitempty"`
	// Underline draws an underline under theme text by default when true.
	Underline *bool `yaml:"underline,omitempty"`
	// Strike draws a strikethrough through theme text by default when true.
	Strike *bool `yaml:"strike,omitempty"`
	// StyleBoxes are named widget frames that widget styles refer to by name.
	StyleBoxes map[string]StyleBox `yaml:"styleBoxes,omitempty"`
	// Types holds the style of each widget type, keyed by button, label, panel, toggle, slider, list, progress_bar or text_field.
	Types map[string]WidgetStyle `yaml:"types,omitempty"`
	// Variations are named styles that extend a widget type's style or another variation, which a widget picks by name.
	Variations map[string]ThemeVariation `yaml:"variations,omitempty"`
}

// ThemeColors holds a Theme's colors, one per gameui.Theme color field; an empty one keeps the base theme's.
type ThemeColors struct {
	PanelBackground string `yaml:"panelBackground,omitempty"`
	PanelBorder     string `yaml:"panelBorder,omitempty"`
	Background      string `yaml:"background,omitempty"`
	Hover           string `yaml:"hover,omitempty"`
	Active          string `yaml:"active,omitempty"`
	FocusedBorder   string `yaml:"focusedBorder,omitempty"`
	Disabled        string `yaml:"disabled,omitempty"`
	Border          string `yaml:"border,omitempty"`
	Text            string `yaml:"text,omitempty"`
	DisabledText    string `yaml:"disabledText,omitempty"`
	MutedText       string `yaml:"mutedText,omitempty"`
	Accent          string `yaml:"accent,omitempty"`
	AccentHover     string `yaml:"accentHover,omitempty"`
	AccentActive    string `yaml:"accentActive,omitempty"`
	Track           string `yaml:"track,omitempty"`
}

// ThemeFont is a Theme's default font; an empty or zero field keeps the base theme's.
type ThemeFont struct {
	// Family is a font family name.
	Family string `yaml:"family,omitempty"`
	// Size is the font size in points; 0 keeps the base theme's.
	Size float32 `yaml:"size,omitempty"`
	// Weight is "light", "normal", "medium", "semibold" or "bold".
	Weight string `yaml:"weight,omitempty"`
	// Italic sets the italic style when true; nil keeps the base theme's.
	Italic *bool `yaml:"italic,omitempty"`
}

// TextOffset is a 2D offset in points, such as a text drop shadow offset.
type TextOffset struct {
	X float32 `yaml:"x,omitempty"`
	Y float32 `yaml:"y,omitempty"`
}

func validateTextOffset(path, where string, off TextOffset) error {
	if !isFinite(off.X) {
		return loaderr.Errorf(path+".x", "set "+path+".x to a finite number", "resource: %s x %v must be finite", where, off.X)
	}
	if !isFinite(off.Y) {
		return loaderr.Errorf(path+".y", "set "+path+".y to a finite number", "resource: %s y %v must be finite", where, off.Y)
	}
	return nil
}

var fontWeights = map[string]core.FontWeight{
	"light":    core.FontWeightLight,
	"normal":   core.FontWeightNormal,
	"medium":   core.FontWeightMedium,
	"semibold": core.FontWeightSemibold,
	"bold":     core.FontWeightBold,
}

// fields lists the color fields with their YAML names and gameui.Theme destinations, in declaration order.
func (c *ThemeColors) fields(t *gamewidget.Theme) []struct {
	name string
	src  string
	dst  *core.Color
} {
	type f = struct {
		name string
		src  string
		dst  *core.Color
	}
	if t == nil {
		t = &gamewidget.Theme{}
	}
	return []f{
		{"panelBackground", c.PanelBackground, &t.PanelBackground},
		{"panelBorder", c.PanelBorder, &t.PanelBorder},
		{"background", c.Background, &t.Background},
		{"hover", c.Hover, &t.Hover},
		{"active", c.Active, &t.Active},
		{"focusedBorder", c.FocusedBorder, &t.FocusedBorder},
		{"disabled", c.Disabled, &t.Disabled},
		{"border", c.Border, &t.Border},
		{"text", c.Text, &t.Text},
		{"disabledText", c.DisabledText, &t.DisabledText},
		{"mutedText", c.MutedText, &t.MutedText},
		{"accent", c.Accent, &t.Accent},
		{"accentHover", c.AccentHover, &t.AccentHover},
		{"accentActive", c.AccentActive, &t.AccentActive},
		{"track", c.Track, &t.Track},
	}
}

// Kind returns KindTheme.
func (t *Theme) Kind() Kind { return KindTheme }

// Validate checks the header, every color, the sizes and the fonts, every style box, and that every variation names its base.
func (t *Theme) Validate() error {
	if t == nil {
		return loaderr.Errorf("", "pass a non-nil *resource.Theme to Validate", "resource: nil theme")
	}
	if err := t.Header.validate(KindTheme); err != nil {
		return err
	}
	for _, f := range t.Colors.fields(nil) {
		if f.src == "" {
			continue
		}
		if _, err := csscolor.Parse(f.src); err != nil {
			return loaderr.Errorf("colors."+f.name, "set the color to a valid CSS color such as #1a1d24 or rgba(26, 29, 36, 1)", "resource: theme color %s %q: %w", f.name, f.src, err)
		}
	}
	for _, s := range []struct {
		name string
		v    *float32
	}{{"padding", t.Padding}, {"cornerRadius", t.CornerRadius}, {"borderWidth", t.BorderWidth}, {"focusWidth", t.FocusWidth}} {
		if s.v != nil {
			if err := checkNonNegative(s.name, "theme "+s.name, *s.v); err != nil {
				return err
			}
		}
	}
	if err := validateThemeFont("font", t.Font); err != nil {
		return err
	}
	if t.Outline != nil {
		if err := checkNonNegative("outline", "theme outline", *t.Outline); err != nil {
			return err
		}
	}
	if t.OutlineColor != "" {
		if _, err := csscolor.Parse(t.OutlineColor); err != nil {
			return loaderr.Errorf("outlineColor", "set the color to a valid CSS color such as #000000 or rgba(0, 0, 0, 0.85)", "resource: theme outlineColor %q: %w", t.OutlineColor, err)
		}
	}
	if t.Shadow != nil {
		if err := validateTextOffset("shadow", "theme shadow", *t.Shadow); err != nil {
			return err
		}
	}
	if t.ShadowColor != "" {
		if _, err := csscolor.Parse(t.ShadowColor); err != nil {
			return loaderr.Errorf("shadowColor", "set the color to a valid CSS color such as #00000088 or rgba(0, 0, 0, 0.5)", "resource: theme shadowColor %q: %w", t.ShadowColor, err)
		}
	}
	if t.ShadowBlur != nil {
		if err := checkNonNegative("shadowBlur", "theme shadowBlur", *t.ShadowBlur); err != nil {
			return err
		}
	}
	return t.validateStyles()
}

// validateThemeFont checks the size and weight of f, the font at path, when f is set.
func validateThemeFont(path string, f *ThemeFont) error {
	if f == nil {
		return nil
	}
	if err := checkNonNegative(path+".size", "theme font size", f.Size); err != nil {
		return err
	}
	if f.Weight != "" {
		if _, ok := fontWeights[f.Weight]; !ok {
			return loaderr.Errorf(path+".weight", "set "+path+".weight to light, normal, medium, semibold, or bold", "resource: theme font weight %q must be light, normal, medium, semibold or bold", f.Weight)
		}
	}
	return nil
}

// ScreenThemes returns a loader for gameui.ScreenBuildOptions.Themes that loads the theme a screen file names from l and applies it over base with ApplyWithImages, loading image style boxes through images (nil leaves them out). A nil base is the theme screens draw with when they name none: gameui.DefaultTheme at gameui.DefaultScreenFontSize. The returned theme watches l.Revision and re-applies itself automatically whenever l reloads a file, so an already built screen or Panel.Theme restyles without rebuilding.
func ScreenThemes(l *Library, base *gamewidget.Theme, images func(path string) (gamewidget.NineSlice, bool)) func(path string) (*gamewidget.Theme, error) {
	return func(path string) (*gamewidget.Theme, error) {
		t, err := l.Theme(path)
		if err != nil {
			return nil, err
		}
		var b gamewidget.Theme
		if base != nil {
			b = *base
		} else {
			b = gamewidget.DefaultTheme()
			b.Font.Size = core.Points(gamewidget.DefaultScreenFontSize)
		}
		th := t.ApplyWithImages(b, images).WithReload(l.Revision, func() (gamewidget.Theme, bool) {
			reloaded, err := l.Theme(path)
			if err != nil {
				return gamewidget.Theme{}, false
			}
			return reloaded.ApplyWithImages(b, images), true
		})
		return &th, nil
	}
}

// Apply returns base with every field the theme sets replaced, as ApplyWithImages does without an image loader, so image style boxes are left out.
func (t *Theme) Apply(base gamewidget.Theme) gamewidget.Theme {
	return t.ApplyWithImages(base, nil)
}

// ApplyWithImages returns base with every field the theme sets replaced. Fields the file leaves out keep base's values, as do gameui.Theme fields a file cannot hold, such as frame drawers. Each entry of types and variations replaces base's Styles entry of the same name. images loads an image style box's nine-slice frame from its project-relative path, with the insets of the image's import sidecar; a box it cannot load, or every image box when images is nil, is left out, so states that name it fall back as if it were unset.
func (t *Theme) ApplyWithImages(base gamewidget.Theme, images func(path string) (gamewidget.NineSlice, bool)) gamewidget.Theme {
	if t == nil {
		return base
	}
	out := base
	for _, f := range t.Colors.fields(&out) {
		if f.src == "" {
			continue
		}
		if c, err := csscolor.Parse(f.src); err == nil {
			*f.dst = c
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
		if w, ok := fontWeights[f.Weight]; ok {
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
		if c, err := csscolor.Parse(t.OutlineColor); err == nil {
			out.TextEffects.OutlineColor = core.SetColor(c)
		}
	}
	if t.Shadow != nil {
		out.TextEffects.Shadow = core.Point{X: core.Points(t.Shadow.X), Y: core.Points(t.Shadow.Y)}
	}
	if t.ShadowColor != "" {
		if c, err := csscolor.Parse(t.ShadowColor); err == nil {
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
	t.applyStyles(&out, images)
	return out
}
