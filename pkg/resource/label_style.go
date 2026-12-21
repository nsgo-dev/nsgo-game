package resource

import (
	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
)

// LabelStyle is a reusable text appearance for labels and HUD text: font, size, color, spacing, and text effects (outline, drop shadow, underline, and strikethrough). Many labels can share one LabelStyle so edits apply everywhere at once.
type LabelStyle struct {
	Header `yaml:",inline"`
	// Name is an optional human-readable name.
	Name string `yaml:"name,omitempty"`
	// Font is a font family name, copied into core.Font.Family: a system family, or one whose font file the app registers with nsgo.Fonts or Scope.RegisterFont. It is not a file path; a path names no family and draws the default font, and game check warns about one.
	Font string `yaml:"font,omitempty"`
	// Size is the font size in points; 0 keeps the caller's default size.
	Size float32 `yaml:"size,omitempty"`
	// Weight is "light", "normal", "medium", "semibold" or "bold".
	Weight string `yaml:"weight,omitempty"`
	// LineHeight is the distance between lines as a multiple of the font's own line height, such as 1.5; 0 keeps the font's.
	LineHeight float32 `yaml:"lineHeight,omitempty"`
	// LetterSpacing is extra space in pixels between adjacent characters at Size, scaled with the text when it is drawn smaller or larger; negative values tighten and 0 adds none.
	LetterSpacing float32 `yaml:"letterSpacing,omitempty"`
	// Italic enables italic rendering when true.
	Italic bool `yaml:"italic,omitempty"`
	// Color is the text fill CSS color, parsed with core.ParseColor.
	Color string `yaml:"color,omitempty"`
	// Outline is the text outline width in points; 0 draws no outline.
	Outline float32 `yaml:"outline,omitempty"`
	// OutlineColor is the text outline CSS color, parsed with core.ParseColor.
	OutlineColor string `yaml:"outlineColor,omitempty"`
	// Shadow is the drop shadow offset in points.
	Shadow *TextOffset `yaml:"shadow,omitempty"`
	// ShadowColor is the drop shadow CSS color, parsed with core.ParseColor.
	ShadowColor string `yaml:"shadowColor,omitempty"`
	// ShadowBlur is the drop shadow blur radius in points (platform text only).
	ShadowBlur float32 `yaml:"shadowBlur,omitempty"`
	// Underline draws a line under the text when true.
	Underline bool `yaml:"underline,omitempty"`
	// Strike draws a line through the text when true.
	Strike bool `yaml:"strike,omitempty"`
}

// Kind returns KindLabelStyle.
func (s *LabelStyle) Kind() Kind { return KindLabelStyle }

// Validate checks the header, font size and weight, spacing, colors, and effect parameters.
func (s *LabelStyle) Validate() error {
	if s == nil {
		return loaderr.Errorf("", "pass a non-nil *resource.LabelStyle to Validate", "resource: nil labelStyle")
	}
	if err := s.Header.validate(KindLabelStyle); err != nil {
		return err
	}
	if err := checkNonNegative("size", "labelStyle size", s.Size); err != nil {
		return err
	}
	if s.Weight != "" {
		if _, ok := fontWeights[s.Weight]; !ok {
			return loaderr.Errorf("weight", "set weight to light, normal, medium, semibold, or bold", "resource: labelStyle weight %q must be light, normal, medium, semibold or bold", s.Weight)
		}
	}
	if err := checkNonNegative("lineHeight", "labelStyle lineHeight", s.LineHeight); err != nil {
		return err
	}
	if !isFinite(s.LetterSpacing) {
		return loaderr.Errorf("letterSpacing", "set letterSpacing to a finite number of pixels", "resource: labelStyle letterSpacing %v must be finite", s.LetterSpacing)
	}
	for _, c := range []struct {
		field, val string
	}{
		{"color", s.Color},
		{"outlineColor", s.OutlineColor},
		{"shadowColor", s.ShadowColor},
	} {
		if c.val == "" {
			continue
		}
		if _, err := csscolor.Parse(c.val); err != nil {
			return loaderr.Errorf(c.field, "set the color to a valid CSS color such as #ffffff or rgba(0, 0, 0, 0.8)", "resource: labelStyle %s %q: %w", c.field, c.val, err)
		}
	}
	if err := checkNonNegative("outline", "labelStyle outline", s.Outline); err != nil {
		return err
	}
	if s.Shadow != nil {
		if err := validateTextOffset("shadow", "labelStyle shadow", *s.Shadow); err != nil {
			return err
		}
	}
	if err := checkNonNegative("shadowBlur", "labelStyle shadowBlur", s.ShadowBlur); err != nil {
		return err
	}
	return nil
}

// Effects converts s's outline, shadow, underline, and strikethrough fields into a text.TextEffects value.
func (s *LabelStyle) Effects() text.TextEffects {
	if s == nil {
		return text.TextEffects{}
	}
	fx := text.TextEffects{
		Outline:    s.Outline,
		ShadowBlur: s.ShadowBlur,
		Underline:  s.Underline,
		Strike:     s.Strike,
	}
	if s.OutlineColor != "" {
		if c, err := csscolor.Parse(s.OutlineColor); err == nil {
			fx.OutlineColor = core.SetColor(c)
		}
	}
	if s.Shadow != nil {
		fx.Shadow = core.Point{X: core.Points(s.Shadow.X), Y: core.Points(s.Shadow.Y)}
	}
	if s.ShadowColor != "" {
		if c, err := csscolor.Parse(s.ShadowColor); err == nil {
			fx.ShadowColor = core.SetColor(c)
		}
	}
	return fx
}

// ApplyLabel applies s's font, size, color, spacing, and text effects onto l. Fields left unset in s preserve l's existing values.
func (s *LabelStyle) ApplyLabel(l *gamewidget.Label) {
	if s == nil || l == nil {
		return
	}
	if s.Font != "" {
		l.Font.Family = s.Font
	}
	if s.Size > 0 {
		l.Font.Size = core.Points(s.Size)
	}
	if w, ok := fontWeights[s.Weight]; ok {
		l.Font.Weight = w
	}
	if s.Italic {
		l.Font.Italic = true
	}
	if s.Color != "" {
		if c, err := csscolor.Parse(s.Color); err == nil {
			l.Color = c
		}
	}
	if s.LineHeight > 0 {
		l.LineHeightScale = s.LineHeight
	}
	if s.LetterSpacing != 0 {
		l.LetterSpacing = s.LetterSpacing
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

// PlatformStyle returns base with every field s sets applied.
func (s *LabelStyle) PlatformStyle(base text.PlatformStyle) text.PlatformStyle {
	if s == nil {
		return base
	}
	out := base
	if s.Font != "" {
		out.Font.Family = s.Font
	}
	if s.Size > 0 {
		out.Font.Size = core.Points(s.Size)
	}
	if w, ok := fontWeights[s.Weight]; ok {
		out.Font.Weight = w
	}
	if s.Italic {
		out.Font.Italic = true
	}
	if s.Color != "" {
		if c, err := csscolor.Parse(s.Color); err == nil {
			out.Color = c
		}
	}
	if s.LineHeight > 0 {
		out.LineHeightScale = s.LineHeight
	}
	if s.LetterSpacing != 0 {
		out.LetterSpacing = s.LetterSpacing
	}
	fx := s.Effects()
	if fx.Outline > 0 {
		out.Effects.Outline = fx.Outline
	}
	if fx.OutlineColor != 0 {
		out.Effects.OutlineColor = fx.OutlineColor
	}
	if fx.Shadow != (core.Point{}) {
		out.Effects.Shadow = fx.Shadow
	}
	if fx.ShadowColor != 0 {
		out.Effects.ShadowColor = fx.ShadowColor
	}
	if fx.ShadowBlur > 0 {
		out.Effects.ShadowBlur = fx.ShadowBlur
	}
	if fx.Underline {
		out.Effects.Underline = true
	}
	if fx.Strike {
		out.Effects.Strike = true
	}
	return out
}
