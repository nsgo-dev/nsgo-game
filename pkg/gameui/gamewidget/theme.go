package gamewidget

import (
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
)

// Theme holds the colors, spacing, corner radius, borders, and default font used to lay out and draw a game UI.
type Theme struct {
	// TextScale multiplies every widget font size, the default Font and per-widget overrides alike, during layout and draw; it is clamped to [MinTextScale, MaxTextScale], and 0 means 1. Root.TextScale, when set, replaces it.
	TextScale float32
	// PanelBackground and PanelBorder style Panel containers.
	PanelBackground core.Color
	PanelBorder     core.Color

	// Background, Hover, Active, Disabled, Border, and FocusedBorder style interactive controls.
	Background    core.Color
	Hover         core.Color
	Active        core.Color
	FocusedBorder core.Color
	Disabled      core.Color
	Border        core.Color

	// Text, DisabledText, MutedText, Accent, AccentHover, AccentActive, and Track style labels, toggles, sliders, and progress bars.
	Text         core.Color
	DisabledText core.Color
	MutedText    core.Color
	Accent       core.Color
	AccentHover  core.Color
	AccentActive core.Color
	Track        core.Color

	// Padding is the default inner padding used for widget intrinsic sizing and spacing.
	Padding float32
	// CornerRadius is the default corner radius for rounded widget surfaces.
	CornerRadius float32
	// BorderWidth is the stroke width for widget borders.
	BorderWidth float32
	// FocusWidth is the stroke width for the focused outline.
	FocusWidth float32
	// Font is the default font used by text-bearing widgets.
	Font core.Font
	// TextEffects is the default outline, drop shadow, underline, and strikethrough applied to text-bearing widgets.
	TextEffects text.TextEffects

	// PanelFrame optionally draws stylized or nine-slice frames for Panel widgets.
	PanelFrame FrameDrawer
	// ButtonFrame optionally draws stylized or nine-slice frames for Button widgets.
	ButtonFrame FrameDrawer
	// FrameDrawer optionally draws stylized or nine-slice frames when a widget has no specific frame drawer.
	FrameDrawer FrameDrawer
	// TextDrawer optionally replaces default Canvas FillText rendering (for example, with a bitmap font renderer).
	TextDrawer TextDrawer
	// TextMeasurer optionally provides text dimensions for layout when using a custom TextDrawer.
	TextMeasurer TextMeasurer
	// FocusRing optionally customizes the focus ring drawn around focused widgets.
	FocusRing *FocusRingStyle
	// Styles holds per-state looks keyed by widget type (StyleTypes) and by variation name; a widget's Variation field picks a variation. A widget with no style keeps the flat fields above.
	Styles map[string]WidgetStyle
	// DisableShaders forces UIMaterial and StyleBoxShader to fall back to flat or image drawing across widgets drawn with this theme.
	DisableShaders bool

	// source optionally refreshes this Theme whenever an underlying resource revision advances (see WithReload).
	source *themeSource
	// drawing is set on the internal resolved Theme copy during Root.Draw so layout measures real text via d.MeasureText.
	drawing *core.Drawing
	// drawingSig caches the per-frame probe of drawing's text engine so measureTextBox does not re-probe on every cache hit.
	drawingSig float32
	// hasDrawingSig reports whether drawingSig has been computed for drawing.
	hasDrawingSig bool
	// measureCache caches text measurements per string, font, width, and wrap/overrun options across frames.
	measureCache *textMeasureCache
	// nativeBackdrop is set on internal resolved Theme copies during Draw when a native BackdropOverlay handles blur/tint.
	nativeBackdrop bool
	// backdropFallback is set on internal resolved Theme copies during Draw when a CPU BackdropFallback is attached.
	backdropFallback *BackdropFallback
	// backdropRoot maps local widget bounds to physical window bounds during BackdropFallback rendering.
	backdropRoot *Root
	// backdropMat tracks the current accumulated affine matrix (viewport + ancestor Transforms) during Draw.
	backdropMat backdropAff2D
	// hasBackdropMat reports whether backdropMat is active for BackdropFallback sampling.
	hasBackdropMat bool
	// nativeSubViewport3D is set on internal resolved Theme copies during Draw when a native SubViewport3DOverlay handles GPU sub-viewports.
	nativeSubViewport3D bool
	// activeClip tracks the current accumulated clip rectangle in window coordinates during Draw for culling off-screen SubViewport3D widgets.
	activeClip    core.Bounds
	hasActiveClip bool
}

type themeSource struct {
	mu       sync.Mutex
	revision func() uint64
	load     func() (Theme, bool)
	lastRev  uint64
	reloaded bool
	cached   Theme
}

func (s *themeSource) sync() (Theme, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.revision != nil && s.load != nil {
		if rev := s.revision(); rev != s.lastRev {
			if next, ok := s.load(); ok {
				next.source = nil
				s.cached = next
				s.reloaded = true
			}
			s.lastRev = rev
		}
	}
	if s.reloaded {
		return s.cached, true
	}
	return Theme{}, false
}

// WithReload returns a copy of t that checks revision during layout, drawing and hit testing and calls reload to refresh its fields whenever the revision changes. It lets a built screen, Root.Theme or Panel.Theme follow a resource.Library across hot reloads without rebuilding widgets. Passing a nil revision or reload returns t unchanged.
func (t Theme) WithReload(revision func() uint64, reload func() (Theme, bool)) Theme {
	if revision == nil || reload == nil {
		return t
	}
	t.source = &themeSource{
		revision: revision,
		load:     reload,
		lastRev:  revision(),
	}
	return t
}

// DefaultTheme returns a high-contrast dark theme suited for in-game overlays and menus.
func DefaultTheme() Theme {
	return Theme{
		TextScale:       1,
		PanelBackground: rgbaColor(0x161b26, 0.92),
		PanelBorder:     core.RGB(0x334155),
		Background:      core.RGB(0x243044),
		Hover:           core.RGB(0x334563),
		Active:          core.RGB(0x1d2738),
		FocusedBorder:   core.RGB(0xfbbf24),
		Disabled:        core.RGB(0x1c2331),
		Border:          core.RGB(0x475569),
		Text:            core.RGB(0xf8fafc),
		DisabledText:    core.RGB(0x64748b),
		MutedText:       core.RGB(0x94a3b8),
		Accent:          core.RGB(0x38bdf8),
		AccentHover:     core.RGB(0x7dd3fc),
		AccentActive:    core.RGB(0x0284c7),
		Track:           core.RGB(0x0f172a),
		Padding:         12,
		CornerRadius:    6,
		BorderWidth:     1.5,
		FocusWidth:      2.5,
		Font: core.Font{
			Size:   16,
			Weight: core.FontWeightMedium,
		},
	}
}

// resolveTheme fills zero fields in t from DefaultTheme so partial custom themes remain usable.
func resolveTheme(t *Theme) Theme {
	def := DefaultTheme()
	if t == nil {
		return def
	}
	out := *t
	if out.source != nil {
		if refreshed, ok := out.source.sync(); ok {
			refreshed.source = out.source
			refreshed.drawing = out.drawing
			refreshed.drawingSig = out.drawingSig
			refreshed.hasDrawingSig = out.hasDrawingSig
			refreshed.measureCache = out.measureCache
			refreshed.nativeBackdrop = out.nativeBackdrop
			refreshed.backdropFallback = out.backdropFallback
			refreshed.backdropRoot = out.backdropRoot
			refreshed.backdropMat = out.backdropMat
			refreshed.hasBackdropMat = out.hasBackdropMat
			out = refreshed
		}
	}
	if out.PanelBackground == 0 {
		out.PanelBackground = def.PanelBackground
	}
	if out.PanelBorder == 0 {
		out.PanelBorder = def.PanelBorder
	}
	if out.Background == 0 {
		out.Background = def.Background
	}
	if out.Hover == 0 {
		out.Hover = def.Hover
	}
	if out.Active == 0 {
		out.Active = def.Active
	}
	if out.FocusedBorder == 0 {
		out.FocusedBorder = def.FocusedBorder
	}
	if out.Disabled == 0 {
		out.Disabled = def.Disabled
	}
	if out.Border == 0 {
		out.Border = def.Border
	}
	if out.Text == 0 {
		out.Text = def.Text
	}
	if out.DisabledText == 0 {
		out.DisabledText = def.DisabledText
	}
	if out.MutedText == 0 {
		out.MutedText = def.MutedText
	}
	if out.Accent == 0 {
		out.Accent = def.Accent
	}
	if out.AccentHover == 0 {
		out.AccentHover = def.AccentHover
	}
	if out.AccentActive == 0 {
		out.AccentActive = def.AccentActive
	}
	if out.Track == 0 {
		out.Track = def.Track
	}
	if out.BorderWidth <= 0 {
		out.BorderWidth = def.BorderWidth
	}
	if out.FocusWidth <= 0 {
		out.FocusWidth = def.FocusWidth
	}
	if out.Font.Size <= 0 {
		out.Font.Size = def.Font.Size
	}
	out.TextScale = clampTextScale(out.TextScale)
	if out.Font.Weight == 0 {
		out.Font.Weight = def.Font.Weight
	}
	return out
}

// MinTextScale and MaxTextScale bound Theme.TextScale, Root.TextScale and ScreenCheckOptions.TextScale.
const (
	MinTextScale float32 = 1
	MaxTextScale float32 = 2
)

// clampTextScale maps a text scale into [MinTextScale, MaxTextScale]; zero, negative and NaN values become MinTextScale.
func clampTextScale(scale float32) float32 {
	if !(scale >= MinTextScale) {
		return MinTextScale
	}
	return min(scale, MaxTextScale)
}

// resolveFont merges an optional per-widget Font override onto the theme's base font and multiplies the result by scale (a resolved Theme.TextScale).
func resolveFont(override, base core.Font, scale float32) core.Font {
	f := base
	if override.Family != "" {
		f.Family = override.Family
	}
	if override.Language != "" {
		f.Language = override.Language
	}
	if override.Size > 0 {
		f.Size = override.Size
	}
	if override.Weight != 0 {
		f.Weight = override.Weight
	}
	if override.Italic {
		f.Italic = true
	}
	if override.Variant != 0 {
		f.Variant = override.Variant
	}
	if f.Size <= 0 {
		f.Size = core.DefaultFontSize
	}
	if scale > 0 && scale != 1 {
		f.Size = core.Points(float32(f.Size) * scale)
	}
	return f
}

// resolveTextEffects merges a widget's TextEffects override onto the theme's default TextEffects.
func resolveTextEffects(override, base text.TextEffects) text.TextEffects {
	out := base
	if override.Outline > 0 {
		out.Outline = override.Outline
	}
	if override.OutlineColor != 0 {
		out.OutlineColor = override.OutlineColor
	}
	if override.Shadow != (core.Point{}) {
		out.Shadow = override.Shadow
	}
	if override.ShadowColor != 0 {
		out.ShadowColor = override.ShadowColor
	}
	if override.ShadowBlur > 0 {
		out.ShadowBlur = override.ShadowBlur
	}
	if override.Underline {
		out.Underline = true
	}
	if override.Strike {
		out.Strike = true
	}
	return out
}

// rgbaColor builds an RGBA color like core.RGBA without arm64 FMA contraction
// (nsgo@v0.7.0 internal/driver/geometry.go contracts alpha*255+0.5 into FMADDS).
// Replace with core.RGBA once https://github.com/nsgo-dev/nsgo/issues/5297 is fixed.
func rgbaColor(hex uint32, alpha float32) core.Color {
	a := uint32(float32(min(max(alpha, 0), 1)*255) + 0.5)
	return core.Color(hex<<8 | a)
}
