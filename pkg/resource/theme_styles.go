package resource

import (
	"maps"
	"slices"
	"strings"

	"github.com/nsgo-dev/game/pkg/loaderr"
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
	// Base names a styled widget type (button, label, panel, toggle, slider, list, progress_bar or text_field) or the variation this one extends.
	Base        string `yaml:"base" schema:"required"`
	WidgetStyle `yaml:",inline"`
}

var styleBoxKinds = []string{"flat", "image", "line"}

// ThemeStyleTypes returns the widget types a theme's types map can style, in a fixed order; they are the names gameui.StyleTypes returns.
func ThemeStyleTypes() []string {
	return []string{"button", "label", "panel", "toggle", "slider", "list", "progress_bar", "text_field"}
}

const colorHint = "set the color to a valid CSS color such as #1a1d24 or rgba(26, 29, 36, 1)"

func checkColor(path, where, v string) error {
	if v == "" {
		return nil
	}
	if _, err := core.ParseColor(v); err != nil {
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
	types := ThemeStyleTypes()
	for _, name := range slices.Sorted(maps.Keys(t.Types)) {
		path := "types." + name
		if !slices.Contains(types, name) {
			return loaderr.Errorf(path, "style one of the widget types "+strings.Join(types, ", "), "resource: theme type %q is not a styled widget type", name)
		}
		if err := t.validateWidgetStyle(path, t.Types[name]); err != nil {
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
		for base := v.Base; !slices.Contains(types, base); {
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
		if err := t.validateWidgetStyle(path, v.WidgetStyle); err != nil {
			return err
		}
	}
	return nil
}

func (t *Theme) validateWidgetStyle(path string, ws WidgetStyle) error {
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

// validate checks the kind, the fields the kind takes, the colors, the sizes and the image path of the style box at path.
func (b StyleBox) validate(path string) error {
	if !slices.Contains(styleBoxKinds, b.Kind) {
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
