package resource

import (
	"github.com/nsgo-dev/game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
)

// Theme is a UI theme for gameui: colors, spacing and font. Every field is optional; uiassets.ApplyTheme overrides only the fields a file sets, so a theme file can restyle a few colors of gameui.DefaultTheme. This package holds only the file's data, so it does not import gameui.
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

// FontWeight returns the weight a theme or label style file names: light, normal, medium, semibold or bold.
func FontWeight(name string) (core.FontWeight, bool) {
	w, ok := fontWeights[name]
	return w, ok
}

// ThemeColor is one of a Theme's colors: its YAML name, which matches the gameui.Theme field of the same name in lower camel case, and the CSS color the file sets, empty when unset.
type ThemeColor struct {
	Name  string
	Value string
}

// List returns the colors in declaration order, set or not.
func (c *ThemeColors) List() []ThemeColor {
	return []ThemeColor{
		{"panelBackground", c.PanelBackground},
		{"panelBorder", c.PanelBorder},
		{"background", c.Background},
		{"hover", c.Hover},
		{"active", c.Active},
		{"focusedBorder", c.FocusedBorder},
		{"disabled", c.Disabled},
		{"border", c.Border},
		{"text", c.Text},
		{"disabledText", c.DisabledText},
		{"mutedText", c.MutedText},
		{"accent", c.Accent},
		{"accentHover", c.AccentHover},
		{"accentActive", c.AccentActive},
		{"track", c.Track},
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
	for _, f := range t.Colors.List() {
		if f.Value == "" {
			continue
		}
		if _, err := core.ParseColor(f.Value); err != nil {
			return loaderr.Errorf("colors."+f.Name, "set the color to a valid CSS color such as #1a1d24 or rgba(26, 29, 36, 1)", "resource: theme color %s %q: %w", f.Name, f.Value, err)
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
		if _, err := core.ParseColor(t.OutlineColor); err != nil {
			return loaderr.Errorf("outlineColor", "set the color to a valid CSS color such as #000000 or rgba(0, 0, 0, 0.85)", "resource: theme outlineColor %q: %w", t.OutlineColor, err)
		}
	}
	if t.Shadow != nil {
		if err := validateTextOffset("shadow", "theme shadow", *t.Shadow); err != nil {
			return err
		}
	}
	if t.ShadowColor != "" {
		if _, err := core.ParseColor(t.ShadowColor); err != nil {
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
