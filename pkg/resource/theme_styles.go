package resource

import (
	"maps"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
)

// StyleBox is a named widget frame: a flat rectangle (kind flat), a nine-slice image (kind image) or a line (kind line). Each kind takes only its own fields.
type StyleBox struct {
	// Kind is flat, image or line.
	Kind string `yaml:"kind" schema:"required,enum=flat|image|line"`
	// Fill is a flat box's CSS fill color.
	Fill string `yaml:"fill,omitempty"`
	// Border is a flat box's border.
	Border *StyleBorder `yaml:"border,omitempty"`
	// Radius is a flat box's corner radius in points.
	Radius float32 `yaml:"radius,omitempty" schema:"minimum=0"`
	// Corners overrides Radius for single corners of a flat box.
	Corners *StyleCorners `yaml:"corners,omitempty"`
	// Shadow is a flat box's drop shadow.
	Shadow *StyleShadow `yaml:"shadow,omitempty"`
	// Expand grows the drawn area past the widget's bounds on each side, in points, without changing layout.
	Expand *StyleSides `yaml:"expand,omitempty"`
	// Image is an image box's project-relative image path; the image's import sidecar gives its nine-slice insets.
	Image string `yaml:"image,omitempty"`
	// Color is a line box's CSS color.
	Color string `yaml:"color,omitempty"`
	// Thickness is a line box's width in points; 0 draws 1 point.
	Thickness float32 `yaml:"thickness,omitempty" schema:"minimum=0"`
	// Vertical runs a line box from top to bottom instead of left to right.
	Vertical bool `yaml:"vertical,omitempty"`
}

// StyleBorder is a flat StyleBox's border, drawn inside the box.
type StyleBorder struct {
	// Width is the width of every side in points.
	Width float32 `yaml:"width,omitempty" schema:"minimum=0"`
	// Color is the border's CSS color.
	Color string `yaml:"color,omitempty"`
	// Top, Right, Bottom and Left override Width for one side.
	Top    *float32 `yaml:"top,omitempty" schema:"minimum=0"`
	Right  *float32 `yaml:"right,omitempty" schema:"minimum=0"`
	Bottom *float32 `yaml:"bottom,omitempty" schema:"minimum=0"`
	Left   *float32 `yaml:"left,omitempty" schema:"minimum=0"`
}

// StyleCorners overrides a flat StyleBox's radius for single corners, in points.
type StyleCorners struct {
	TopLeft     *float32 `yaml:"topLeft,omitempty" schema:"minimum=0"`
	TopRight    *float32 `yaml:"topRight,omitempty" schema:"minimum=0"`
	BottomRight *float32 `yaml:"bottomRight,omitempty" schema:"minimum=0"`
	BottomLeft  *float32 `yaml:"bottomLeft,omitempty" schema:"minimum=0"`
}

// StyleShadow is a flat StyleBox's drop shadow: the box's shape grown by Size, moved by Offset and filled with Color under the box.
type StyleShadow struct {
	// Color is the shadow's CSS color.
	Color string `yaml:"color"`
	// Size grows the shadow past the box on every side, in points.
	Size float32 `yaml:"size,omitempty" schema:"minimum=0"`
	// Offset moves the shadow, in points.
	Offset *TextOffset `yaml:"offset,omitempty"`
}

// StyleSides holds a length in points for each side of a box.
type StyleSides struct {
	Top    float32 `yaml:"top,omitempty" schema:"minimum=0"`
	Right  float32 `yaml:"right,omitempty" schema:"minimum=0"`
	Bottom float32 `yaml:"bottom,omitempty" schema:"minimum=0"`
	Left   float32 `yaml:"left,omitempty" schema:"minimum=0"`
}

// WidgetStyle is the look of a widget type in its normal, hover, pressed, disabled and focus states, and its font. A field a state leaves out resolves as gameui.WidgetStyle describes.
type WidgetStyle struct {
	Normal   *ThemeStateStyle `yaml:"normal,omitempty"`
	Hover    *ThemeStateStyle `yaml:"hover,omitempty"`
	Pressed  *ThemeStateStyle `yaml:"pressed,omitempty"`
	Disabled *ThemeStateStyle `yaml:"disabled,omitempty"`
	// Focus takes only box, drawn over the focused widget in place of the focus ring.
	Focus *ThemeStateStyle `yaml:"focus,omitempty"`
	// Font overrides the theme's font field by field.
	Font *ThemeFont `yaml:"font,omitempty"`
	// Parts styles the parts a widget draws besides its frame, by part name: track, fill and thumb for slider; track, knob and check for toggle; fill for progress_bar; track and thumb for scrollbar. A part left out keeps the theme's colors.
	Parts map[string]ThemePartStyle `yaml:"parts,omitempty"`
}

// ThemePartStyle is the style box of one widget part, such as a slider's thumb, in each state. Each names one of the theme's styleBoxes, and a state left out resolves like a state's box.
type ThemePartStyle struct {
	Normal   string `yaml:"normal,omitempty"`
	Hover    string `yaml:"hover,omitempty"`
	Pressed  string `yaml:"pressed,omitempty"`
	Disabled string `yaml:"disabled,omitempty"`
}

// ThemeStateStyle is a widget style's look in one state.
type ThemeStateStyle struct {
	// Box names one of the theme's styleBoxes.
	Box string `yaml:"box,omitempty"`
	// TextColor is the text's CSS color.
	TextColor string `yaml:"textColor,omitempty"`
	// Offset moves the text, in points.
	Offset *TextOffset `yaml:"offset,omitempty"`
}

// ThemeVariation is a named style that extends Base, a widget type or another variation: every state and font field it sets overrides Base's.
type ThemeVariation struct {
	// Base names a styled widget type (button, label, panel, toggle, slider, list, progress_bar, text_field or scrollbar) or the variation this one extends.
	Base        string `yaml:"base" schema:"required"`
	WidgetStyle `yaml:",inline"`
}

var styleBoxKinds = map[string]gamewidget.StyleBoxKind{
	"flat":  gamewidget.StyleBoxFlat,
	"image": gamewidget.StyleBoxImage,
	"line":  gamewidget.StyleBoxLine,
}

const colorHint = "set the color to a valid CSS color such as #1a1d24 or rgba(26, 29, 36, 1)"

func checkColor(path, where, v string) error {
	if v == "" {
		return nil
	}
	if _, err := csscolor.Parse(v); err != nil {
		return loaderr.Errorf(path, colorHint, "resource: %s %q: %w", where, v, err)
	}
	return nil
}

// validateStyles checks every style box, the widget type names, every state's box name, color and offset, and that every variation's bases end at a widget type without a cycle.
func (t *Theme) validateStyles() error {
	for _, name := range slices.Sorted(maps.Keys(t.StyleBoxes)) {
		if err := t.StyleBoxes[name].validate("styleBoxes." + name); err != nil {
			return err
		}
	}
	types := gamewidget.StyleTypes()
	for _, name := range slices.Sorted(maps.Keys(t.Types)) {
		path := "types." + name
		if !slices.Contains(types, name) {
			return loaderr.Errorf(path, "style one of the widget types "+strings.Join(types, ", "), "resource: theme type %q is not a styled widget type", name)
		}
		if err := t.validateWidgetStyle(path, name, t.Types[name]); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(t.Variations)) {
		path := "variations." + name
		v := t.Variations[name]
		if slices.Contains(types, name) {
			return loaderr.Errorf(path, "rename the variation; "+name+" is a widget type, which types styles", "resource: theme variation %q has a widget type's name", name)
		}
		if v.Base == "" {
			return loaderr.Errorf(path+".base", "set base to the widget type or variation the variation extends, such as button", "resource: theme variation %q has no base", name)
		}
		seen := []string{name}
		base := v.Base
		for !slices.Contains(types, base) {
			next, ok := t.Variations[base]
			if !ok {
				return loaderr.Errorf(path+".base", "set base to a widget type ("+strings.Join(types, ", ")+") or another variation", "resource: theme variation %q extends unknown style %q", name, base)
			}
			if slices.Contains(seen, base) {
				return loaderr.Errorf(path+".base", "break the cycle so the variation's bases end at a widget type", "resource: theme variation %q extends itself through %s", name, strings.Join(append(seen, base), " -> "))
			}
			seen = append(seen, base)
			base = next.Base
		}
		if err := t.validateWidgetStyle(path, base, v.WidgetStyle); err != nil {
			return err
		}
	}
	return nil
}

// validateWidgetStyle checks the style at path of a widget of typeName: its states, its font and its parts.
func (t *Theme) validateWidgetStyle(path, typeName string, ws WidgetStyle) error {
	if typeName == gamewidget.StyleTypeScrollbar {
		for _, f := range []struct {
			name string
			set  bool
		}{{"normal", ws.Normal != nil}, {"hover", ws.Hover != nil}, {"pressed", ws.Pressed != nil}, {"disabled", ws.Disabled != nil}, {"focus", ws.Focus != nil}, {"font", ws.Font != nil}} {
			if f.set {
				return loaderr.Errorf(path+"."+f.name, "remove "+f.name+"; a scrollbar style takes only parts (track and thumb)", "resource: theme style %s of a scrollbar cannot have %s", path, f.name)
			}
		}
	}
	if err := t.validateParts(path, typeName, ws.Parts); err != nil {
		return err
	}
	for _, s := range []struct {
		name string
		st   *ThemeStateStyle
	}{{"normal", ws.Normal}, {"hover", ws.Hover}, {"pressed", ws.Pressed}, {"disabled", ws.Disabled}, {"focus", ws.Focus}} {
		if s.st == nil {
			continue
		}
		sp := path + "." + s.name
		if s.st.Box != "" {
			if _, ok := t.StyleBoxes[s.st.Box]; !ok {
				return loaderr.Errorf(sp+".box", "set box to the name of one of the theme's styleBoxes", "resource: theme style %s names unknown style box %q", sp, s.st.Box)
			}
		}
		if s.name == "focus" && (s.st.TextColor != "" || s.st.Offset != nil) {
			return loaderr.Errorf(sp, "leave only box in focus; the text keeps its look from the other states", "resource: theme style %s may set only box", sp)
		}
		if err := checkColor(sp+".textColor", "theme style "+sp+" textColor", s.st.TextColor); err != nil {
			return err
		}
		if s.st.Offset != nil {
			if err := validateTextOffset(sp+".offset", "theme style "+sp+" offset", *s.st.Offset); err != nil {
				return err
			}
		}
	}
	return validateThemeFont(path+".font", ws.Font)
}

// validateParts checks that every part at path is one a widget of typeName draws and that its boxes name the theme's styleBoxes.
func (t *Theme) validateParts(path, typeName string, parts map[string]ThemePartStyle) error {
	allowed := gamewidget.StyleParts(typeName)
	for _, name := range slices.Sorted(maps.Keys(parts)) {
		pp := path + ".parts." + name
		if !slices.Contains(allowed, name) {
			if len(allowed) == 0 {
				return loaderr.Errorf(path+".parts", "remove parts; only slider, toggle, progress_bar and scrollbar styles take parts", "resource: theme style %s cannot have parts; the %s type draws none", path, typeName)
			}
			return loaderr.Errorf(pp, "name one of the "+typeName+" parts "+strings.Join(allowed, ", "), "resource: theme style %s has unknown part %q", path, name)
		}
		p := parts[name]
		for _, s := range []struct{ state, box string }{{"normal", p.Normal}, {"hover", p.Hover}, {"pressed", p.Pressed}, {"disabled", p.Disabled}} {
			if s.box == "" {
				continue
			}
			if _, ok := t.StyleBoxes[s.box]; !ok {
				return loaderr.Errorf(pp+"."+s.state, "set "+s.state+" to the name of one of the theme's styleBoxes", "resource: theme part %s names unknown style box %q", pp+"."+s.state, s.box)
			}
		}
	}
	return nil
}

// validate checks the kind, the fields the kind takes, the colors, the sizes and the image path of the style box at path.
func (b StyleBox) validate(path string) error {
	if _, ok := styleBoxKinds[b.Kind]; !ok {
		return loaderr.Errorf(path+".kind", "set kind to flat, image or line", "resource: theme style box %s kind %q is invalid", path, b.Kind)
	}
	fields := []struct {
		name  string
		set   bool
		kinds string
	}{
		{"fill", b.Fill != "", "flat"},
		{"border", b.Border != nil, "flat"},
		{"radius", b.Radius != 0, "flat"},
		{"corners", b.Corners != nil, "flat"},
		{"shadow", b.Shadow != nil, "flat"},
		{"image", b.Image != "", "image"},
		{"color", b.Color != "", "line"},
		{"thickness", b.Thickness != 0, "line"},
		{"vertical", b.Vertical, "line"},
	}
	for _, f := range fields {
		if f.set && f.kinds != b.Kind {
			return loaderr.Errorf(path+"."+f.name, "remove "+f.name+", or set kind to "+f.kinds, "resource: theme style box %s of kind %s cannot have %s", path, b.Kind, f.name)
		}
	}
	if b.Kind == "image" && !validResourcePath(b.Image) {
		return loaderr.Errorf(path+".image", "set image to the slash-separated project-relative path of an image", "resource: theme style box %s image %q is invalid", path, b.Image)
	}
	if b.Kind == "line" && b.Color == "" {
		return loaderr.Errorf(path+".color", "set color to the line's CSS color", "resource: theme style box %s of kind line has no color", path)
	}
	if err := checkColor(path+".fill", "theme style box "+path+" fill", b.Fill); err != nil {
		return err
	}
	if err := checkColor(path+".color", "theme style box "+path+" color", b.Color); err != nil {
		return err
	}
	sizes := []struct {
		field string
		v     *float32
	}{{"radius", &b.Radius}, {"thickness", &b.Thickness}}
	if br := b.Border; br != nil {
		if err := checkColor(path+".border.color", "theme style box "+path+" border color", br.Color); err != nil {
			return err
		}
		sizes = append(sizes, []struct {
			field string
			v     *float32
		}{{"border.width", &br.Width}, {"border.top", br.Top}, {"border.right", br.Right}, {"border.bottom", br.Bottom}, {"border.left", br.Left}}...)
	}
	if c := b.Corners; c != nil {
		sizes = append(sizes, []struct {
			field string
			v     *float32
		}{{"corners.topLeft", c.TopLeft}, {"corners.topRight", c.TopRight}, {"corners.bottomRight", c.BottomRight}, {"corners.bottomLeft", c.BottomLeft}}...)
	}
	if s := b.Shadow; s != nil {
		if s.Color == "" {
			return loaderr.Errorf(path+".shadow.color", "set shadow.color to the shadow's CSS color", "resource: theme style box %s shadow has no color", path)
		}
		if err := checkColor(path+".shadow.color", "theme style box "+path+" shadow color", s.Color); err != nil {
			return err
		}
		if s.Offset != nil {
			if err := validateTextOffset(path+".shadow.offset", "theme style box "+path+" shadow offset", *s.Offset); err != nil {
				return err
			}
		}
		sizes = append(sizes, struct {
			field string
			v     *float32
		}{"shadow.size", &s.Size})
	}
	if e := b.Expand; e != nil {
		sizes = append(sizes, []struct {
			field string
			v     *float32
		}{{"expand.top", &e.Top}, {"expand.right", &e.Right}, {"expand.bottom", &e.Bottom}, {"expand.left", &e.Left}}...)
	}
	for _, s := range sizes {
		if s.v == nil {
			continue
		}
		if err := checkNonNegative(path+"."+s.field, "theme style box "+path+" "+s.field, *s.v); err != nil {
			return err
		}
	}
	return nil
}

func parsedColor(s string) core.Color {
	if s == "" {
		return 0
	}
	c, err := csscolor.Parse(s)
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

// gameuiBox converts b, loading an image box's frame through images, and reports whether it could.
func (b StyleBox) gameuiBox(images func(string) (gamewidget.NineSlice, bool)) (*gamewidget.StyleBox, bool) {
	out := &gamewidget.StyleBox{Kind: styleBoxKinds[b.Kind]}
	if e := b.Expand; e != nil {
		out.Expand = core.Edges{Top: core.Points(e.Top), Right: core.Points(e.Right), Bottom: core.Points(e.Bottom), Left: core.Points(e.Left)}
	}
	switch out.Kind {
	case gamewidget.StyleBoxImage:
		if images == nil {
			return nil, false
		}
		ns, ok := images(b.Image)
		if !ok {
			return nil, false
		}
		out.Image = ns
	case gamewidget.StyleBoxLine:
		out.Color = parsedColor(b.Color)
		out.Thickness = b.Thickness
		out.Vertical = b.Vertical
	default:
		out.Fill = parsedColor(b.Fill)
		if br := b.Border; br != nil {
			out.BorderColor = parsedColor(br.Color)
			out.BorderWidth = core.Edges{Top: orWidth(br.Top, br.Width), Right: orWidth(br.Right, br.Width), Bottom: orWidth(br.Bottom, br.Width), Left: orWidth(br.Left, br.Width)}
		}
		out.Radius = gamewidget.UniformCorners(b.Radius)
		if c := b.Corners; c != nil {
			out.Radius = gamewidget.CornerRadii{TopLeft: orRadius(c.TopLeft, b.Radius), TopRight: orRadius(c.TopRight, b.Radius), BottomRight: orRadius(c.BottomRight, b.Radius), BottomLeft: orRadius(c.BottomLeft, b.Radius)}
		}
		if s := b.Shadow; s != nil {
			out.Shadow = gamewidget.BoxShadow{Color: parsedColor(s.Color), Size: s.Size}
			if s.Offset != nil {
				out.Shadow.Offset = core.Point{X: core.Points(s.Offset.X), Y: core.Points(s.Offset.Y)}
			}
		}
	}
	return out, true
}

func gameuiFont(f *ThemeFont) core.Font {
	var out core.Font
	if f == nil {
		return out
	}
	out.Family = f.Family
	out.Size = core.Points(f.Size)
	out.Weight = fontWeights[f.Weight]
	out.Italic = f.Italic != nil && *f.Italic
	return out
}

func gameuiStateStyle(s *ThemeStateStyle, boxes map[string]*gamewidget.StyleBox) gamewidget.StateStyle {
	var out gamewidget.StateStyle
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

func gameuiParts(parts map[string]ThemePartStyle, boxes map[string]*gamewidget.StyleBox) map[string]gamewidget.PartStyle {
	if len(parts) == 0 {
		return nil
	}
	out := make(map[string]gamewidget.PartStyle, len(parts))
	for name, p := range parts {
		out[name] = gamewidget.PartStyle{Normal: boxes[p.Normal], Hover: boxes[p.Hover], Pressed: boxes[p.Pressed], Disabled: boxes[p.Disabled]}
	}
	return out
}

func gameuiWidgetStyle(base string, ws WidgetStyle, boxes map[string]*gamewidget.StyleBox) gamewidget.WidgetStyle {
	return gamewidget.WidgetStyle{
		Base:     base,
		Normal:   gameuiStateStyle(ws.Normal, boxes),
		Hover:    gameuiStateStyle(ws.Hover, boxes),
		Pressed:  gameuiStateStyle(ws.Pressed, boxes),
		Disabled: gameuiStateStyle(ws.Disabled, boxes),
		Focus:    gameuiStateStyle(ws.Focus, boxes),
		Font:     gameuiFont(ws.Font),
		Parts:    gameuiParts(ws.Parts, boxes),
	}
}

// applyStyles writes the theme's types and variations onto out.Styles, copying out's map first so base's stays unchanged.
func (t *Theme) applyStyles(out *gamewidget.Theme, images func(string) (gamewidget.NineSlice, bool)) {
	if len(t.Types) == 0 && len(t.Variations) == 0 {
		return
	}
	boxes := make(map[string]*gamewidget.StyleBox, len(t.StyleBoxes))
	for name, b := range t.StyleBoxes {
		if gb, ok := b.gameuiBox(images); ok {
			boxes[name] = gb
		}
	}
	styles := make(map[string]gamewidget.WidgetStyle, len(out.Styles)+len(t.Types)+len(t.Variations))
	maps.Copy(styles, out.Styles)
	for name, ws := range t.Types {
		styles[name] = gameuiWidgetStyle("", ws, boxes)
	}
	for name, v := range t.Variations {
		styles[name] = gameuiWidgetStyle(v.Base, v.WidgetStyle, boxes)
	}
	out.Styles = styles
}
