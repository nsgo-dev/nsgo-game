package gamewidget

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
)

// DefaultScreenFontSize is the default virtual font size in points used for screen files when a node omits fontSize.
const DefaultScreenFontSize float32 = 12

// DeviceProfile describes a reference display size, safe-area insets, and device class used to preview and validate screens.
type DeviceProfile struct {
	// ID is the machine identifier (for example "phone", "tablet", "desktop", "ultrawide").
	ID string
	// Name is the human-readable profile name (for example "Phone 19.5:9 (notch)").
	Name string
	// Class is the device class matched against ScreenNodeDoc.DeviceClasses.
	Class DeviceClass
	// Width and Height are the virtual canvas dimensions in points at this aspect ratio.
	Width  float32
	Height float32
	// SafeArea specifies the notch, rounded-corner, and home-indicator insets in virtual points.
	SafeArea core.Edges
	// TitleBar specifies the desktop hidden title-bar control area in virtual points; zero in full screen or with the system title bar.
	TitleBar core.Edges
	// Touch reports whether this device uses touch input (and enforces minimum touch target size).
	Touch bool
}

// ReferenceDevices returns the four standard reference profiles for a 640×360 design canvas:
// Phone 19.5:9 with a notch (780×360), Tablet 4:3 (640×480), Desktop 16:9 (640×360), and Ultrawide 21:9 (840×360).
func ReferenceDevices() []DeviceProfile {
	return ReferenceDevicesFor(640, 360)
}

// ReferenceDevicesFor returns the four standard reference profiles scaled to match a screen's design size:
// Phone 19.5:9 with a notch, Tablet 4:3, Desktop 16:9, and Ultrawide 21:9.
func ReferenceDevicesFor(designW, designH float32) []DeviceProfile {
	if designW <= 0 {
		designW = 640
	}
	if designH <= 0 {
		designH = 360
	}
	scale := designH / 360
	phoneW := designH * 19.5 / 9.0
	tabletH := max(designH, designW*3.0/4.0)
	ultraW := designH * 21.0 / 9.0
	return []DeviceProfile{
		{
			ID:     "phone",
			Name:   "Phone 19.5:9 (notch)",
			Class:  DevicePhone,
			Width:  phoneW,
			Height: designH,
			SafeArea: core.Edges{
				Left:   core.Points(44 * scale),
				Right:  core.Points(44 * scale),
				Top:    0,
				Bottom: core.Points(20 * scale),
			},
			Touch: true,
		},
		{
			ID:     "tablet",
			Name:   "Tablet 4:3",
			Class:  DeviceTablet,
			Width:  designW,
			Height: tabletH,
			SafeArea: core.Edges{
				Top:    core.Points(20 * scale),
				Bottom: core.Points(20 * scale),
			},
			Touch: true,
		},
		{
			ID:     "desktop",
			Name:   "Desktop 16:9",
			Class:  DeviceDesktop,
			Width:  designW,
			Height: designH,
			Touch:  false,
		},
		{
			ID:     "ultrawide",
			Name:   "Ultrawide 21:9",
			Class:  DeviceUltrawide,
			Width:  ultraW,
			Height: designH,
			Touch:  false,
		},
	}
}

// PortraitReferenceDevices returns the two standard portrait phone reference profiles for a 640×360 design canvas:
// Phone 9:19.5 (portrait) (360×780) with top notch and bottom home-indicator insets,
// and Phone 9:19.5 (mobile browser) (360×780) with top and bottom browser toolbar insets.
func PortraitReferenceDevices() []DeviceProfile {
	return PortraitReferenceDevicesFor(640, 360)
}

// PortraitReferenceDevicesFor returns portrait phone reference profiles scaled to match a screen's design size:
// Phone 9:19.5 (portrait) with top notch and bottom home-indicator insets,
// and Phone 9:19.5 (mobile browser) with top and bottom browser toolbar insets.
func PortraitReferenceDevicesFor(designW, designH float32) []DeviceProfile {
	if !isPositiveFinite32(designW) {
		designW = 640
	}
	if !isPositiveFinite32(designH) {
		designH = 360
	}
	short := min(designW, designH)
	scale := short / 360
	phoneH := short * 19.5 / 9.0
	return []DeviceProfile{
		{
			ID:     "phone-portrait",
			Name:   "Phone 9:19.5 (portrait)",
			Class:  DevicePhone,
			Width:  short,
			Height: phoneH,
			SafeArea: core.Edges{
				Top:    core.Points(44 * scale),
				Bottom: core.Points(34 * scale),
			},
			Touch: true,
		},
		{
			ID:     "phone-portrait-browser",
			Name:   "Phone 9:19.5 (mobile browser)",
			Class:  DevicePhone,
			Width:  short,
			Height: phoneH,
			SafeArea: core.Edges{
				Top:    core.Points(92 * scale),
				Bottom: core.Points(68 * scale),
			},
			Touch: true,
		},
	}
}

// DesktopTitleBarDevicesFor returns desktop 16:9 and ultrawide 21:9 reference profiles with macOS-style (top-left) and Windows-style (top-right) hidden title-bar controls scaled to a screen's design size.
func DesktopTitleBarDevicesFor(designW, designH float32) []DeviceProfile {
	if designW <= 0 {
		designW = 640
	}
	if designH <= 0 {
		designH = 360
	}
	scale := designH / 360
	ultraW := designH * 21.0 / 9.0
	macOS := core.Edges{
		Top:  core.Points(28 * scale),
		Left: core.Points(78 * scale),
	}
	windows := core.Edges{
		Top:   core.Points(32 * scale),
		Right: core.Points(138 * scale),
	}
	return []DeviceProfile{
		{
			ID:       "desktop-macos",
			Name:     "Desktop 16:9 (macOS)",
			Class:    DeviceDesktop,
			Width:    designW,
			Height:   designH,
			TitleBar: macOS,
		},
		{
			ID:       "desktop-windows",
			Name:     "Desktop 16:9 (Windows)",
			Class:    DeviceDesktop,
			Width:    designW,
			Height:   designH,
			TitleBar: windows,
		},
		{
			ID:       "ultrawide-macos",
			Name:     "Ultrawide 21:9 (macOS)",
			Class:    DeviceUltrawide,
			Width:    ultraW,
			Height:   designH,
			TitleBar: macOS,
		},
		{
			ID:       "ultrawide-windows",
			Name:     "Ultrawide 21:9 (Windows)",
			Class:    DeviceUltrawide,
			Width:    ultraW,
			Height:   designH,
			TitleBar: windows,
		},
	}
}

// MeasureScreenText estimates single-line text width and height in virtual points for screen layout and overflow checks.
// Full-width CJK and East Asian glyphs measure at 1.0× fontSize, spaces at 0.25× fontSize, and other glyphs at 0.5× fontSize.
// When fontSize <= 0, DefaultScreenFontSize (12) is used.
func MeasureScreenText(text string, fontSize float32) (width, height float32) {
	if fontSize <= 0 {
		fontSize = DefaultScreenFontSize
	}
	var w float32
	for _, r := range text {
		switch {
		case isWideScreenRune(r):
			w += fontSize
		case r == ' ':
			w += float32(fontSize * 0.25)
		default:
			w += float32(fontSize * 0.5)
		}
	}
	return w, fontSize * 1.25
}

func isWideScreenRune(r rune) bool {
	return (r >= 0x3000 && r <= 0x9FFF) ||
		(r >= 0xAC00 && r <= 0xD7AF) ||
		(r >= 0xF900 && r <= 0xFAFF) ||
		(r >= 0xFF00 && r <= 0xFFEF) ||
		(r >= 0x20000 && r <= 0x2FA1F)
}

func screenTextMeasurer(text string, font core.Font) (float32, float32) {
	return MeasureScreenText(text, float32(font.Size))
}

// ScreenClip is a playable animation clip registered on a BuiltScreen by name.
// *animclip.Player implements ScreenClip.
type ScreenClip interface {
	Play()
	Pause()
	Restart()
	Seek(at time.Duration)
	Update(dt time.Duration)
	Playing() bool
	Done() bool
}

type screenEventClip interface {
	SetOnEvent(fn func(name string))
}

// ScreenBuildOptions configures BuildScreen.
type ScreenBuildOptions struct {
	// SafeArea specifies the display safe-area insets in virtual points (for notches, rounded corners, and home indicators).
	SafeArea core.Edges
	// TitleBar specifies the desktop hidden title-bar control area in virtual points from desktop.TitleBar; zero in full screen or with the system title bar.
	TitleBar core.Edges
	// DeviceClass selects which conditional nodes (ScreenNodeDoc.DeviceClasses) are visible.
	// When empty, no device-class filtering is applied and all nodes remain visible.
	DeviceClass DeviceClass
	// ViewportWidth and ViewportHeight optionally override the Viewport's virtual dimensions (for example 780×360 for a 19.5:9 phone).
	// When zero, the document's DesignWidth and DesignHeight are used.
	ViewportWidth  float32
	ViewportHeight float32
	// Text resolves localization textKey values. When nil and Catalog is set, Catalog.T(Locale, key) is used; when both are nil, the key itself is displayed.
	Text func(key string) string
	// Bindings resolves declarative node properties from screen files. When set, values are applied initially and updated from subscriptions; call BuiltScreen.Dispose to release them.
	Bindings *Bindings
	// Catalog optionally resolves textKey values when Text is nil.
	Catalog *l10n.Catalog
	// Locale optionally selects the locale in Catalog (empty uses Catalog's active locale).
	Locale string
	// Theme optionally overrides the built Root's theme; nil uses DefaultTheme tuned for DefaultScreenFontSize and screen text measurement.
	Theme *Theme
	// Themes optionally loads the theme a screen file names in ScreenDoc.Theme, called with its project-relative path; the theme it returns replaces Theme. When nil, a screen's theme field is not loaded and Theme applies. Pass resource.ScreenThemes to load *.theme.yaml files through a resource.Library.
	Themes func(path string) (*Theme, error)
	// OnClick optionally binds click callbacks by node ID for button and touch_button nodes.
	// BuildScreen returns a *loaderr.Error if a key names no node or a node that does not accept clicks, unless IgnoreUnknownCallbacks is true.
	OnClick map[string]func()
	// OnChange optionally binds value-change callbacks by node ID for slider nodes.
	// BuildScreen returns a *loaderr.Error if a key names no node or a node that does not accept change callbacks, unless IgnoreUnknownCallbacks is true.
	OnChange map[string]func(float32)
	// OnToggle optionally binds checked-change callbacks by node ID for toggle nodes.
	// BuildScreen returns a *loaderr.Error if a key names no node or a node that does not accept toggle callbacks, unless IgnoreUnknownCallbacks is true.
	OnToggle map[string]func(bool)
	// OnSubmit optionally binds submit callbacks by callback ID (ScreenNodeDoc.OnSubmit, or node ID when OnSubmit is omitted) for text_field nodes.
	// BuildScreen returns a *loaderr.Error if a key names no text_field callback or a node of another type, unless IgnoreUnknownCallbacks is true.
	OnSubmit map[string]func(string)
	// OnLink optionally binds link callbacks by node ID for rich_label nodes; the callback receives the activated span's link ID.
	// BuildScreen returns a *loaderr.Error if a key names no node or a node that does not accept link callbacks, unless IgnoreUnknownCallbacks is true.
	OnLink map[string]func(string)
	// IgnoreUnknownCallbacks disables callback key validation in BuildScreen so one callback map can be shared across several screens.
	IgnoreUnknownCallbacks bool
	// Custom maps custom node kind strings (ScreenNodeDoc.Kind) to constructors returning a CustomWidget.
	// BuildScreen returns a *loaderr.Error if a custom node names an unregistered kind, unless IgnoreUnknownCustom is true.
	Custom map[string]func(node ScreenNodeDoc) CustomWidget
	// IgnoreUnknownCustom disables unregistered custom-kind refusal in BuildScreen (used by layout previews and schema-only checks).
	IgnoreUnknownCustom bool
	// Sprites optionally resolves a node's Sprite path (and optional SpriteFrame) into a core.ImageSource and source rectangle.
	Sprites func(path, frame string) (core.ImageSource, core.Bounds, bool)
	// SpriteInsets optionally resolves a node's Sprite path (and optional SpriteFrame) into nine-slice insets
	// (typically fed from sprite.Atlas.Slices[frame]). Used by image nodes with scale: nine_slice.
	SpriteInsets func(path, frame string) (NineSliceInsets, bool)
	// Actions supplies the current input bindings for prompt and action_bar nodes.
	Actions *input.Actions
	// DeviceTracker supplies the active input device for prompts. Nil starts on the keyboard.
	DeviceTracker *input.DeviceTracker
	// Prompts resolves bindings through the project's glyph set and explicit prompt overrides.
	Prompts *input.PromptTable
	// PromptSprites resolves a prompt's Icon key into an image and source rectangle.
	// When nil or the key is missing, the prompt displays text.
	PromptSprites func(icon string) (core.ImageSource, core.Bounds, bool)
	// Animations optionally loads and binds each animation declared in ScreenDoc.Animations
	// (called with the built screen, animation name, and project-relative animation path).
	// Pass animclip.ScreenAnimations(clips) to load *.animation.yaml files through a resource.Library or animclip.ClipMap.
	Animations func(screen *BuiltScreen, name, path string) (ScreenClip, error)
	// Shaders optionally resolves custom shader names declared in ScreenMaterialDoc.Shader into compiled *core.ShaderProgram values.
	Shaders func(name string) (*core.ShaderProgram, error)
	// Viewports3D optionally resolves a viewport3d node into a SubViewport3DRenderer (for example, pass scenemodel.ScreenViewports3D to load node.Scene).
	Viewports3D func(node ScreenNodeDoc) (SubViewport3DRenderer, error)
	// OnEvent optionally handles named cue events emitted by playing screen animations.
	OnEvent func(name string)
}

type screenToggleEntry struct {
	id       string
	group    string
	widget   *Toggle
	onToggle func(bool)
}

type builtNodeRecord struct {
	doc            ScreenNodeDoc
	widget         Widget
	effectiveClass deviceClassFilter
	deviceHidden   bool
	appHidden      bool
	parentCanvas   *ScreenCanvas
	itemIndex      int
	nodePrompts    []*screenPrompt
	baseBG         core.Color
	baseTextColor  core.Color
	activeTextKey  string
}

// BuiltScreen is the runtime UI tree constructed from a *.screen.yaml document.
type BuiltScreen struct {
	// Root is the interactive gameui.Root configured with the screen's Viewport and theme.
	Root *Root
	// Navigator is a SpatialNavigator attached to Root with explicit focus-order overrides wired.
	Navigator *SpatialNavigator
	// Doc is a clone of the ScreenDoc this screen was built from.
	Doc *ScreenDoc
	// Canvas is the root ScreenCanvas child of Root.
	Canvas *ScreenCanvas
	// Nodes maps canvas node IDs to their built widgets. Mount the native reconnect
	// overlay separately with Doc.ControllerReconnectPanel.
	Nodes map[string]Widget
	// FocusOrder lists focusable widgets that declared an explicit focusOrder, sorted ascending.
	FocusOrder []Widget
	// OnEvent, when set, is called with the name of each animation clip event playback crosses.
	OnEvent func(name string)

	records      []builtNodeRecord
	recordByID   map[string]int
	prompts      []*screenPrompt
	toggles      map[string]*screenToggleEntry
	toggleGroups map[string][]*screenToggleEntry
	safeArea     core.Edges
	titleBar     core.Edges
	anims        map[string]ScreenClip
	animOrder    []string
	listItems    map[string]string
	buildOpts    ScreenBuildOptions
	themeLoader  func(path string) (*Theme, error)
	textLookup   func(key string) string
	sprites      func(path, frame string) (core.ImageSource, core.Bounds, bool)
	spriteInsets func(path, frame string) (NineSliceInsets, bool)
	stateSets    map[screenStateKey]*builtStateSet
	nodeStates   map[string][]*builtStateSet
	bindingStops []func()
}

func effectiveSafeArea(safeArea, titleBar core.Edges) core.Edges {
	out := core.Edges{
		Top:    core.Points(clampSafeInset(safeArea.Top)),
		Right:  core.Points(clampSafeInset(safeArea.Right)),
		Bottom: core.Points(clampSafeInset(safeArea.Bottom)),
		Left:   core.Points(clampSafeInset(safeArea.Left)),
	}
	if tbTop := core.Points(clampSafeInset(titleBar.Top)); tbTop > out.Top {
		out.Top = tbTop
	}
	return out
}

// Widget returns the built Widget with id, or nil if no node has that ID.
func (s *BuiltScreen) Widget(id string) Widget {
	if s == nil {
		return nil
	}
	return s.Nodes[id]
}

// Material returns the UIMaterial attached to the built node with id, or nil if the node does not exist or has no material.
func (s *BuiltScreen) Material(id string) *UIMaterial {
	return WidgetMaterial(s.Widget(id))
}

// Backdrop returns the BackdropEffect attached to the built node with id, or nil if the node does not exist or has no backdrop.
func (s *BuiltScreen) Backdrop(id string) *BackdropEffect {
	return WidgetBackdrop(s.Widget(id))
}

// SetValue updates the value of a progress_bar, image_progress, or slider node with id,
// clamped to the widget's [min, max] range. Non-finite values are ignored. For slider nodes,
// OnChange fires when the clamped value differs from the current value.
// Returns true if id matched a value widget and v was finite.
func (s *BuiltScreen) SetValue(id string, v float32) bool {
	if s == nil || !isFinite32(v) {
		return false
	}
	switch w := s.Nodes[id].(type) {
	case *ProgressBar:
		lo, hi := progressBounds(w.Min, w.Max)
		w.Value = clampf(v, lo, hi)
		return true
	case *ImageProgress:
		lo, hi := progressBounds(w.Min, w.Max)
		w.Value = clampf(v, lo, hi)
		return true
	case *Slider:
		w.SetValue(v)
		return true
	case *SpinBox:
		w.SetValue(float64(v))
		return true
	default:
		return false
	}
}

// Value returns the current value of a progress_bar, image_progress, slider, or spin_box node with id.
func (s *BuiltScreen) Value(id string) (float32, bool) {
	if s == nil {
		return 0, false
	}
	switch w := s.Nodes[id].(type) {
	case *ProgressBar:
		return w.Value, true
	case *ImageProgress:
		return w.Value, true
	case *Slider:
		return w.Value, true
	case *SpinBox:
		return float32(w.clampedValue()), true
	default:
		return 0, false
	}
}

// SetChecked updates the checked state of a toggle node with id. When checked is true on a
// toggle belonging to a radio group, other checked toggles in the same group are turned off
// first (invoking their OnToggle callbacks with false). Invokes this toggle's OnToggle callback
// if its state changed. Returns true if id matched a toggle node.
func (s *BuiltScreen) SetChecked(id string, checked bool) bool {
	if s == nil {
		return false
	}
	entry, ok := s.toggles[id]
	if !ok || entry == nil || entry.widget == nil {
		return false
	}
	if entry.widget.Checked == checked {
		return true
	}
	entry.widget.Checked = checked
	var cleared []*screenToggleEntry
	if checked && entry.group != "" {
		for _, peer := range s.toggleGroups[entry.group] {
			if peer == entry || !peer.widget.Checked {
				continue
			}
			peer.widget.Checked = false
			cleared = append(cleared, peer)
		}
	}
	for _, peer := range cleared {
		if peer.onToggle != nil {
			peer.onToggle(false)
		}
	}
	if entry.onToggle != nil && entry.widget.Checked == checked {
		entry.onToggle(checked)
	}
	return true
}

// Checked returns the current checked state of a toggle node with id.
func (s *BuiltScreen) Checked(id string) (bool, bool) {
	if s == nil {
		return false, false
	}
	w, ok := s.Nodes[id].(*Toggle)
	if !ok {
		return false, false
	}
	return w.Checked, true
}

// Instance constructs a fresh widget tree from a resolved list item screen fragment.
// name may be a fragment path (such as "screens/parts/mail_item.screen.yaml"), the ID of a
// list node in this screen (such as "mail"), the fragment's Name field, or the fragment's base
// filename stem (such as "mail_item"). The returned Widget is a *ScreenCanvas whose Widget(id)
// method looks up any node inside the instantiated fragment. Returns nil if no matching fragment exists.
func (s *BuiltScreen) Instance(name string) Widget {
	if s == nil || s.Doc == nil || name == "" || len(s.Doc.itemDocs) == 0 {
		return nil
	}
	var itemDoc *ScreenDoc
	if d, ok := s.Doc.itemDocs[name]; ok {
		itemDoc = d
	} else if itemPath, ok := s.listItems[name]; ok {
		itemDoc = s.Doc.itemDocs[itemPath]
	} else {
		for _, p := range slices.Sorted(maps.Keys(s.Doc.itemDocs)) {
			d := s.Doc.itemDocs[p]
			if d != nil && d.Name == name {
				itemDoc = d
				break
			}
			base := path.Base(p)
			stem := strings.TrimSuffix(strings.TrimSuffix(base, ".screen.yaml"), ".screen.yml")
			if stem == name || base == name {
				itemDoc = d
				break
			}
		}
	}
	if itemDoc == nil {
		return nil
	}
	return buildListItemInstance(itemDoc, s.buildOpts)
}

func buildListItemInstance(itemDoc *ScreenDoc, opts ScreenBuildOptions) Widget {
	if itemDoc == nil {
		return nil
	}
	itemOpts := opts
	itemOpts.SafeArea = core.Edges{}
	itemOpts.TitleBar = core.Edges{}
	itemOpts.ViewportWidth = 0
	itemOpts.ViewportHeight = 0
	itemOpts.Animations = nil
	itemOpts.OnEvent = nil
	itemOpts.IgnoreUnknownCallbacks = true
	inst, err := buildScreen(itemDoc, itemOpts)
	if err != nil || inst == nil || inst.Canvas == nil {
		return nil
	}
	return inst.Canvas
}

// SetSafeArea updates the safe-area insets used by subsequent Layout and Draw calls without clearing any active title-bar inset.
func (s *BuiltScreen) SetSafeArea(insets core.Edges) {
	if s == nil || s.Canvas == nil {
		return
	}
	s.safeArea = insets
	s.Canvas.SafeArea = effectiveSafeArea(s.safeArea, s.titleBar)
}

// SetTitleBar updates the desktop hidden title-bar insets used by subsequent Layout and Draw calls. Pass desktop.TitleBar(cx) from a desktop game; passing zero edges in full screen or with a system title bar clears the title-bar inset while keeping the platform safe area.
func (s *BuiltScreen) SetTitleBar(insets core.Edges) {
	if s == nil || s.Canvas == nil {
		return
	}
	s.titleBar = insets
	s.Canvas.SafeArea = effectiveSafeArea(s.safeArea, s.titleBar)
}

// SetDeviceClass updates conditional visibility for all nodes carrying deviceClasses restrictions.
// Passing an empty DeviceClass makes all non-disjoint nodes visible.
func (s *BuiltScreen) SetDeviceClass(class DeviceClass) {
	if s == nil {
		return
	}
	for i := range s.records {
		rec := &s.records[i]
		if !rec.effectiveClass.restricted {
			continue
		}
		visible := rec.effectiveClass.matches(class)
		if !rec.deviceHidden {
			rec.appHidden = widgetHidden(rec.widget)
		}
		rec.deviceHidden = !visible
		setWidgetHidden(rec.widget, rec.appHidden || rec.deviceHidden)
	}
}

// SetHidden records application-controlled visibility for the node with id.
// Use this method for nodes restricted by deviceClasses so the setting is
// retained while the node is filtered out and restored when its class matches.
func (s *BuiltScreen) SetHidden(id string, hidden bool) {
	if s == nil {
		return
	}
	for i := range s.records {
		rec := &s.records[i]
		if rec.doc.ID != id {
			continue
		}
		rec.appHidden = hidden
		setWidgetHidden(rec.widget, hidden || rec.deviceHidden)
		return
	}
}

// SetTextLookup refreshes all localized text nodes using fn (or the raw textKey when fn is nil).
func (s *BuiltScreen) SetTextLookup(fn func(key string) string) {
	if s == nil {
		return
	}
	s.textLookup = fn
	resolve := func(key string) string {
		if key == "" {
			return ""
		}
		if fn != nil {
			return fn(key)
		}
		return key
	}
	for _, prompt := range s.prompts {
		if prompt.labelKey != "" {
			prompt.caption = resolve(prompt.labelKey)
		}
	}
	for i := range s.records {
		rec := &s.records[i]
		if rec.doc.TooltipKey != "" {
			setWidgetTooltipText(rec.widget, resolve(rec.doc.TooltipKey))
		}
		if rec.doc.Type == NodeTabs {
			if tb, ok := rec.widget.(*Tabs); ok {
				for ti := range tb.Tabs {
					if tb.Tabs[ti].TextKey != "" {
						tb.Tabs[ti].Text = resolve(tb.Tabs[ti].TextKey)
					}
				}
				tb.Refresh()
			}
			continue
		}
		if rec.doc.Type == NodeTextField {
			if rec.doc.PlaceholderKey != "" {
				if tf, ok := rec.widget.(*TextField); ok {
					tf.Placeholder = resolve(rec.doc.PlaceholderKey)
				}
			}
			continue
		}
		key := rec.doc.TextKey
		if rec.activeTextKey != "" {
			key = rec.activeTextKey
		}
		if key == "" {
			continue
		}
		txt := resolve(key)
		switch w := rec.widget.(type) {
		case *Label:
			w.Text = txt
		case *RichLabel:
			w.Markup = txt
			w.Parse()
		case *Button:
			w.Text = txt
		case *TouchButton:
			w.Text = txt
		case *ProgressBar:
			w.Label = txt
		case *Slider:
			w.Label = txt
		case *Toggle:
			w.Label = txt
		case *ColorButton:
			w.Text = txt
		}
	}
}

// ApplyCatalog refreshes all localized text nodes from cat for locale (or cat's fallback locale when locale is empty).
func (s *BuiltScreen) ApplyCatalog(cat *l10n.Catalog, locale string) {
	if cat == nil {
		s.SetTextLookup(nil)
		return
	}
	loc := locale
	if loc == "" {
		loc = cat.FallbackLocale()
	}
	s.SetTextLookup(func(key string) string {
		return cat.T(loc, key)
	})
}

// Layout delegates to s.Root.Layout(bounds).
func (s *BuiltScreen) Layout(bounds core.Bounds) {
	if s != nil && s.Root != nil {
		s.Root.Layout(bounds)
	}
}

// Draw delegates to s.Root.Draw(d, bounds).
func (s *BuiltScreen) Draw(d *core.Drawing, bounds core.Bounds) {
	if s != nil && s.Root != nil {
		s.Root.Draw(d, bounds)
	}
}

// ReloadTheme re-runs ScreenBuildOptions.Themes for Doc.Theme and updates Root.Theme with the result.
// It is a no-op returning nil when the screen names no theme or was built without a Themes loader.
func (s *BuiltScreen) ReloadTheme() error {
	if s == nil || s.Doc == nil || s.Doc.Theme == "" || s.themeLoader == nil || s.Root == nil {
		return nil
	}
	loaded, err := s.themeLoader(s.Doc.Theme)
	if err != nil {
		return fmt.Errorf("gameui: screen theme %s: %w", s.Doc.Theme, err)
	}
	if loaded == nil {
		return fmt.Errorf("gameui: screen theme %s: loader returned no theme", s.Doc.Theme)
	}
	th := resolveTheme(loaded)
	s.Root.Theme = &th
	s.buildOpts.Theme = &th
	return nil
}

// AttachInput mounts the hidden native input layer for text_field nodes in this screen.
func (s *BuiltScreen) AttachInput(cx *core.Scope) core.Node {
	if s == nil || s.Root == nil {
		return nil
	}
	return s.Root.AttachInput(cx)
}

// SetAnimation registers or replaces a named animation clip on s.
// If clip supports event callbacks (such as *animclip.Player), its events are routed to s.OnEvent.
// Passing nil removes the named animation.
func (s *BuiltScreen) SetAnimation(name string, clip ScreenClip) {
	if s == nil || name == "" {
		return
	}
	if clip == nil {
		if s.anims != nil {
			delete(s.anims, name)
			s.animOrder = slices.Sorted(maps.Keys(s.anims))
		}
		return
	}
	if s.anims == nil {
		s.anims = make(map[string]ScreenClip)
	}
	if ec, ok := clip.(screenEventClip); ok {
		ec.SetOnEvent(func(ev string) {
			if s.OnEvent != nil {
				s.OnEvent(ev)
			}
		})
	}
	_, existed := s.anims[name]
	s.anims[name] = clip
	if !existed {
		s.animOrder = slices.Sorted(maps.Keys(s.anims))
	}
}

// Animation returns the registered ScreenClip named name, or nil if none is registered.
func (s *BuiltScreen) Animation(name string) ScreenClip {
	if s == nil || s.anims == nil {
		return nil
	}
	return s.anims[name]
}

// Play restarts and plays the named animation clip from time 0.
// It returns true if name is registered on s and false otherwise.
func (s *BuiltScreen) Play(name string) bool {
	clip := s.Animation(name)
	if clip == nil {
		return false
	}
	clip.Restart()
	return true
}

// Stop pauses the named animation clip if registered.
func (s *BuiltScreen) Stop(name string) {
	if clip := s.Animation(name); clip != nil {
		clip.Pause()
	}
}

// StopAll pauses every animation clip registered on s.
func (s *BuiltScreen) StopAll() {
	if s == nil {
		return
	}
	for _, name := range s.animOrder {
		if clip := s.anims[name]; clip != nil {
			clip.Pause()
		}
	}
}

// Update advances every animation clip already playing on s when Update starts, by dt in deterministic name order,
// and advances Root physics (ScrollList inertia/bounce and touch long-press detection).
// Clips started from an OnEvent callback begin advancing on the next Update; clips stopped or replaced from OnEvent stop immediately.
func (s *BuiltScreen) Update(dt time.Duration) {
	if s == nil || dt <= 0 {
		return
	}
	if s.Root != nil {
		s.Root.Update(dt)
	}
	if len(s.animOrder) == 0 {
		return
	}
	type activeClip struct {
		name string
		clip ScreenClip
	}
	var active []activeClip
	for _, name := range s.animOrder {
		if clip := s.anims[name]; clip != nil && clip.Playing() {
			active = append(active, activeClip{name: name, clip: clip})
		}
	}
	for _, item := range active {
		if s.anims[item.name] == item.clip && item.clip.Playing() {
			item.clip.Update(dt)
		}
	}
}

// BuildScreen constructs a runtime BuiltScreen (including a configured gameui.Root, Viewport, safe-area anchoring,
// localized text, device-class visibility, and focus-order navigation) from doc.
// Screens that instance other *.screen.yaml fragments must be resolved with ResolveScreen first.
func BuildScreen(doc *ScreenDoc, opts ScreenBuildOptions) (*BuiltScreen, error) {
	if err := ValidateScreen(doc); err != nil {
		return nil, err
	}
	if doc.RefersToScreens() {
		return nil, ErrUnresolvedScreen
	}
	return buildScreen(doc, opts)
}

func buildScreen(doc *ScreenDoc, opts ScreenBuildOptions) (*BuiltScreen, error) {
	if err := validateScreenCallbacks(doc, opts); err != nil {
		return nil, err
	}
	if err := validateScreenCustomKinds(doc, opts); err != nil {
		return nil, err
	}

	themeLoader := opts.Themes
	if doc.Theme != "" && opts.Themes != nil {
		loaded, err := opts.Themes(doc.Theme)
		if err != nil {
			return nil, fmt.Errorf("gameui: screen theme %s: %w", doc.Theme, err)
		}
		if loaded == nil {
			return nil, fmt.Errorf("gameui: screen theme %s: loader returned no theme", doc.Theme)
		}
		opts.Theme = loaded
	}
	// List items instanced into this screen draw with its theme, whatever theme their own files name.
	opts.Themes = nil
	var th Theme
	if opts.Theme != nil {
		th = resolveTheme(opts.Theme)
	} else {
		th = DefaultTheme()
		th.Font.Size = core.Points(DefaultScreenFontSize)
	}

	resolveText := opts.Text
	if resolveText == nil && opts.Catalog != nil {
		cat := opts.Catalog
		loc := opts.Locale
		if loc == "" {
			loc = cat.FallbackLocale()
		}
		resolveText = func(key string) string {
			return cat.T(loc, key)
		}
	}
	textFor := func(key string) string {
		if key == "" {
			return ""
		}
		if resolveText != nil {
			return resolveText(key)
		}
		return key
	}

	vw := doc.DesignWidth
	vh := doc.DesignHeight
	if opts.ViewportWidth > 0 {
		vw = opts.ViewportWidth
	}
	if opts.ViewportHeight > 0 {
		vh = opts.ViewportHeight
	}
	vp := NewViewport(vw, vh, doc.EffectiveScaleMode())
	vp.LetterboxColor = core.Transparent

	canvas := &ScreenCanvas{
		SafeArea: effectiveSafeArea(opts.SafeArea, opts.TitleBar),
		Items:    make([]AnchoredItem, 0, len(doc.Nodes)),
	}
	built := &BuiltScreen{
		Doc:          doc.Clone(),
		Canvas:       canvas,
		Nodes:        make(map[string]Widget),
		recordByID:   make(map[string]int),
		OnEvent:      opts.OnEvent,
		toggles:      make(map[string]*screenToggleEntry),
		toggleGroups: make(map[string][]*screenToggleEntry),
		safeArea:     opts.SafeArea,
		titleBar:     opts.TitleBar,
		listItems:    make(map[string]string),
		buildOpts:    opts,
		themeLoader:  themeLoader,
		textLookup:   resolveText,
		sprites:      opts.Sprites,
		spriteInsets: opts.SpriteInsets,
	}
	canvas.nodes = built.Nodes

	type focusEntry struct {
		order  int
		widget Widget
	}
	var focusEntries []focusEntry

	var buildNode func(n ScreenNodeDoc, inherited deviceClassFilter, parentCanvas *ScreenCanvas, itemIndex int) (Widget, error)
	buildNode = func(n ScreenNodeDoc, inherited deviceClassFilter, parentCanvas *ScreenCanvas, itemIndex int) (Widget, error) {
		effClasses := intersectDeviceClasses(inherited, n.DeviceClasses)
		hidden := !effClasses.matches(opts.DeviceClass)

		var bgColor core.Color
		if n.Background != "" {
			c, err := csscolor.Parse(n.Background)
			if err != nil {
				return nil, fmt.Errorf("gameui: node %q background: %w", n.ID, err)
			}
			bgColor = c
		}
		var textColor core.Color
		if n.TextColor != "" {
			c, err := csscolor.Parse(n.TextColor)
			if err != nil {
				return nil, fmt.Errorf("gameui: node %q textColor: %w", n.ID, err)
			}
			textColor = c
		}
		var font core.Font
		if n.FontSize > 0 {
			font.Size = core.Points(n.FontSize)
		}
		var textFX text.TextEffects
		if n.Outline > 0 {
			textFX.Outline = n.Outline
		}
		if n.OutlineColor != "" {
			c, err := csscolor.Parse(n.OutlineColor)
			if err != nil {
				return nil, fmt.Errorf("gameui: node %q outlineColor: %w", n.ID, err)
			}
			textFX.OutlineColor = core.SetColor(c)
		}
		if n.Shadow != nil {
			textFX.Shadow = core.Point{X: core.Points(n.Shadow.X), Y: core.Points(n.Shadow.Y)}
		}
		if n.ShadowColor != "" {
			c, err := csscolor.Parse(n.ShadowColor)
			if err != nil {
				return nil, fmt.Errorf("gameui: node %q shadowColor: %w", n.ID, err)
			}
			textFX.ShadowColor = core.SetColor(c)
		}
		if n.ShadowBlur > 0 {
			textFX.ShadowBlur = n.ShadowBlur
		}
		textFX.Underline = n.Underline
		textFX.Strike = n.Strike
		pad := n.Padding.Edges()

		width := n.Width
		if n.SizeMode == SizeFitText {
			width = 0
		}

		var w Widget
		var nodePrompts []*screenPrompt
		switch n.Type {
		case NodeVBox:
			box := &VBox{
				Spacing:            n.Spacing,
				Padding:            pad,
				Variation:          n.Variation,
				Width:              width,
				Height:             n.Height,
				Hidden:             hidden,
				ClipContents:       n.ClipContents,
				screenCornerRadius: n.CornerRadius,
				Children:           make([]Widget, 0, len(n.Children)),
			}
			if n.Material != nil || n.Backdrop != nil {
				box.screenBG = bgColor
			} else if bgColor != 0 {
				cr := n.CornerRadius
				box.DrawBackground = func(d *core.Drawing, b core.Bounds) {
					d.SetFillColor(bgColor).FillPath(rectPath(float32(b.Origin.X), float32(b.Origin.Y), float32(b.Size.Width), float32(b.Size.Height), max(0, cr)), core.NonZero)
				}
			}
			for _, ch := range n.Children {
				cw, err := buildNode(ch, effClasses, nil, -1)
				if err != nil {
					return nil, err
				}
				box.Children = append(box.Children, cw)
			}
			w = box

		case NodeHBox:
			box := &HBox{
				Spacing:            n.Spacing,
				Padding:            pad,
				Variation:          n.Variation,
				Width:              width,
				Height:             n.Height,
				Hidden:             hidden,
				ClipContents:       n.ClipContents,
				screenCornerRadius: n.CornerRadius,
				Children:           make([]Widget, 0, len(n.Children)),
			}
			if n.Material != nil || n.Backdrop != nil {
				box.screenBG = bgColor
			} else if bgColor != 0 {
				cr := n.CornerRadius
				box.DrawBackground = func(d *core.Drawing, b core.Bounds) {
					d.SetFillColor(bgColor).FillPath(rectPath(float32(b.Origin.X), float32(b.Origin.Y), float32(b.Size.Width), float32(b.Size.Height), max(0, cr)), core.NonZero)
				}
			}
			for _, ch := range n.Children {
				cw, err := buildNode(ch, effClasses, nil, -1)
				if err != nil {
					return nil, err
				}
				box.Children = append(box.Children, cw)
			}
			w = box

		case NodeGrid:
			grid := &Grid{
				Columns:      n.Columns,
				Spacing:      n.Spacing,
				HSpacing:     n.HSpacing,
				VSpacing:     n.VSpacing,
				Padding:      pad,
				Width:        width,
				Height:       n.Height,
				Hidden:       hidden,
				ClipContents: n.ClipContents,
				Background:   bgColor,
				CornerRadius: n.CornerRadius,
				Variation:    n.Variation,
				Children:     make([]Widget, 0, len(n.Children)),
			}
			for _, ch := range n.Children {
				cw, err := buildNode(ch, effClasses, nil, -1)
				if err != nil {
					return nil, err
				}
				grid.Children = append(grid.Children, cw)
			}
			w = grid

		case NodeFlow:
			dir := Horizontal
			if n.Direction != "" {
				dir, _ = ParseScrollDirection(n.Direction)
			}
			just, _ := ParseJustify(n.Justify)
			fl := &Flow{
				Direction:    dir,
				Spacing:      n.Spacing,
				LineSpacing:  n.LineSpacing,
				Justify:      just,
				Padding:      pad,
				Width:        width,
				Height:       n.Height,
				Hidden:       hidden,
				ClipContents: n.ClipContents,
				Background:   bgColor,
				CornerRadius: n.CornerRadius,
				Variation:    n.Variation,
				Children:     make([]Widget, 0, len(n.Children)),
			}
			for _, ch := range n.Children {
				cw, err := buildNode(ch, effClasses, nil, -1)
				if err != nil {
					return nil, err
				}
				fl.Children = append(fl.Children, cw)
			}
			w = fl

		case NodeAspectBox:
			stretch, _ := ParseAspectStretch(n.Stretch)
			var child Widget
			if n.Child != nil {
				cw, err := buildNode(*n.Child, effClasses, nil, -1)
				if err != nil {
					return nil, err
				}
				child = cw
			}
			w = &AspectBox{
				Child:        child,
				Ratio:        n.Ratio,
				Stretch:      stretch,
				Padding:      pad,
				Width:        width,
				Height:       n.Height,
				Hidden:       hidden,
				Background:   bgColor,
				CornerRadius: n.CornerRadius,
				Variation:    n.Variation,
			}

		case NodeScroll:
			vert := true
			if n.Vertical != nil {
				vert = *n.Vertical
			} else if n.Horizontal {
				vert = false
			}
			inertia := true
			if n.Inertia != nil {
				inertia = *n.Inertia
			}
			sb, _ := ParseScrollbarVisibility(n.ScrollbarVisible)
			var child Widget
			if n.Child != nil {
				cw, err := buildNode(*n.Child, effClasses, nil, -1)
				if err != nil {
					return nil, err
				}
				child = cw
			}
			w = &Scroll{
				Child:            child,
				Vertical:         vert,
				Horizontal:       n.Horizontal,
				Inertia:          inertia,
				ScrollbarVisible: sb,
				Padding:          pad,
				FocusOrder:       n.FocusOrder,
				Width:            width,
				Height:           n.Height,
				Hidden:           hidden,
				Background:       bgColor,
				CornerRadius:     n.CornerRadius,
				Variation:        n.Variation,
			}

		case NodeTabs:
			tabs := make([]Tab, len(n.Tabs))
			for ti, td := range n.Tabs {
				var tc Widget
				if td.Child != nil {
					cw, err := buildNode(*td.Child, effClasses, nil, -1)
					if err != nil {
						return nil, err
					}
					tc = cw
				}
				tabs[ti] = Tab{
					Text:    textFor(td.TextKey),
					TextKey: td.TextKey,
					Child:   tc,
				}
			}
			tb := &Tabs{
				Tabs:         tabs,
				Selected:     n.Selected,
				TabHeight:    n.TabHeight,
				TabSpacing:   n.TabSpacing,
				Spacing:      n.Spacing,
				Padding:      pad,
				FocusOrder:   n.FocusOrder,
				Width:        width,
				Height:       n.Height,
				Hidden:       hidden,
				Background:   bgColor,
				CornerRadius: n.CornerRadius,
				Variation:    n.Variation,
			}
			tb.Refresh()
			w = tb

		case NodeSplitContainer:
			orient := SplitHorizontal
			if n.Direction != "" {
				orient, _ = ParseSplitOrientation(n.Direction)
			}
			var first, second Widget
			if len(n.Children) > 0 {
				cw, err := buildNode(n.Children[0], effClasses, nil, -1)
				if err != nil {
					return nil, err
				}
				first = cw
			}
			if len(n.Children) > 1 {
				cw, err := buildNode(n.Children[1], effClasses, nil, -1)
				if err != nil {
					return nil, err
				}
				second = cw
			}
			sc := &SplitContainer{
				First:        first,
				Second:       second,
				Orientation:  orient,
				SplitRatio:   n.SplitRatio,
				MinFirst:     n.MinFirst,
				MinSecond:    n.MinSecond,
				GrabberWidth: n.GrabberWidth,
				Draggable:    clonePtrVal(n.Draggable),
				Collapsed:    n.Collapsed,
				ClipContents: n.ClipContents,
				Padding:      pad,
				FocusOrder:   n.FocusOrder,
				Width:        width,
				Height:       n.Height,
				Hidden:       hidden,
				Background:   bgColor,
				CornerRadius: n.CornerRadius,
				Variation:    n.Variation,
			}
			w = sc

		case NodeContainer:
			sub := &ScreenCanvas{
				Background:   bgColor,
				CornerRadius: n.CornerRadius,
				Variation:    n.Variation,
				Width:        width,
				Height:       n.Height,
				Hidden:       hidden,
				ClipContents: n.ClipContents,
				Items:        make([]AnchoredItem, 0, len(n.Children)),
			}
			for _, ch := range n.Children {
				childIdx := len(sub.Items)
				cw, err := buildNode(ch, effClasses, sub, childIdx)
				if err != nil {
					return nil, err
				}
				sub.Items = append(sub.Items, makeAnchoredItem(ch, cw))
			}
			w = sub

		case NodeLabel:
			align := core.TextAlignStart
			if n.Anchor == AnchorTopCenter || n.Anchor == AnchorCenter || n.Anchor == AnchorBottomCenter {
				align = core.TextAlignCenter
			}
			w = &Label{
				Text:         textFor(n.TextKey),
				Variation:    n.Variation,
				Color:        textColor,
				Background:   bgColor,
				CornerRadius: n.CornerRadius,
				Padding:      pad,
				Font:         font,
				Effects:      textFX,
				TextAlign:    align,
				Wrap:         parseScreenWrap(n.Wrap),
				Overrun:      parseScreenOverrun(n.Overrun),
				MaxLines:     n.MaxLines,
				Width:        width,
				Height:       n.Height,
				Hidden:       hidden,
			}

		case NodeRichLabel:
			rich := &RichLabel{
				Markup:     textFor(n.TextKey),
				Variation:  n.Variation,
				Color:      textColor,
				Font:       font,
				Width:      width,
				Height:     n.Height,
				FocusOrder: n.FocusOrder,
				Hidden:     hidden,
				OnLink:     opts.OnLink[n.ID],
			}
			rich.Parse()
			w = rich

		case NodeButton:
			btn := &Button{
				Text:         textFor(n.TextKey),
				Variation:    n.Variation,
				OnClick:      opts.OnClick[n.ID],
				Font:         font,
				Effects:      textFX,
				Wrap:         parseScreenWrap(n.Wrap),
				Overrun:      parseScreenOverrun(n.Overrun),
				MaxLines:     n.MaxLines,
				TextColor:    textColor,
				Background:   bgColor,
				CornerRadius: n.CornerRadius,
				Padding:      pad,
				FocusOrder:   n.FocusOrder,
				TouchHitSize: n.TouchHitSize,
				Width:        width,
				Height:       n.Height,
				Hidden:       hidden,
			}
			w = btn

		case NodePrompt, NodeActionBar:
			box := &HBox{
				Spacing: n.Spacing,
				Padding: pad,
				Width:   width,
				Height:  n.Height,
				Hidden:  hidden,
				Align:   AlignCenter,
			}
			if bgColor != 0 {
				box.DrawBackground = func(d *core.Drawing, b core.Bounds) {
					d.SetFillColor(bgColor).FillPath(rectPath(float32(b.Origin.X), float32(b.Origin.Y), float32(b.Size.Width), float32(b.Size.Height), n.CornerRadius), core.NonZero)
				}
			}
			addPrompt := func(row *HBox, action, key, caption string) {
				prompt := &screenPrompt{
					action:   action,
					labelKey: key,
					caption:  caption,
					icon:     &SpriteRow{Width: 16, Height: 16},
					text:     &Label{Font: font, Effects: textFX, Color: textColor},
				}
				row.Children = []Widget{prompt.icon, prompt.text}
				built.prompts = append(built.prompts, prompt)
				nodePrompts = append(nodePrompts, prompt)
			}
			if n.Type == NodePrompt {
				addPrompt(box, n.Action, n.Label, textFor(n.Label))
			} else {
				for _, action := range n.Actions {
					item := &HBox{Spacing: 4, Align: AlignCenter}
					addPrompt(item, action, "", action)
					box.Children = append(box.Children, item)
				}
			}
			w = box

		case NodeSpriteRow:
			sr := &SpriteRow{
				SpritePath:  n.Sprite,
				SpriteFrame: n.SpriteFrame,
				Count:       n.SpriteCount,
				Spacing:     n.Spacing,
				Color:       bgColor,
				Width:       width,
				Height:      n.Height,
				Hidden:      hidden,
			}
			if n.Sprite != "" && opts.Sprites != nil {
				if img, src, ok := opts.Sprites(n.Sprite, n.SpriteFrame); ok {
					sr.Image = img
					sr.Src = src
					sr.HasImage = true
				}
			}
			w = sr

		case NodeImage:
			scale := n.Scale
			if scale == "" {
				scale = ImageScaleSimple
			}
			im := &Image{
				SpritePath:  n.Sprite,
				SpriteFrame: n.SpriteFrame,
				Scale:       scale,
				Color:       bgColor,
				Width:       width,
				Height:      n.Height,
				Hidden:      hidden,
			}
			if n.Sprite != "" && opts.Sprites != nil {
				if img, src, ok := opts.Sprites(n.Sprite, n.SpriteFrame); ok {
					im.Image = img
					im.Src = src
					im.HasImage = true
				}
			}
			if n.Sprite != "" && opts.SpriteInsets != nil {
				if ins, ok := opts.SpriteInsets(n.Sprite, n.SpriteFrame); ok {
					im.Insets = ins
				}
			}
			w = im

		case NodeColorRect:
			w = &ColorRect{
				Color:        bgColor,
				CornerRadius: n.CornerRadius,
				Width:        width,
				Height:       n.Height,
				Hidden:       hidden,
			}

		case NodeImageProgress:
			ip := &ImageProgress{
				Value:      n.Value,
				Min:        n.Min,
				Max:        n.Max,
				StartAngle: n.StartAngle,
				Span:       n.Span,
				Width:      width,
				Height:     n.Height,
				Hidden:     hidden,
			}
			if fill, ok := ParseFillMode(n.Fill); ok {
				ip.Fill = fill
			}
			if opts.Sprites != nil {
				layers := []struct {
					path string
					out  **NineSlice
				}{
					{n.Under, &ip.Under},
					{n.Progress, &ip.Progress},
					{n.Over, &ip.Over},
				}
				for _, layer := range layers {
					if layer.path == "" {
						continue
					}
					if img, src, ok := opts.Sprites(layer.path, ""); ok {
						*layer.out = &NineSlice{Image: img, Src: src}
					}
				}
			}
			w = ip

		case NodeTouchStick:
			w = &TouchStick{
				HitSize:   n.TouchHitSize,
				BaseColor: bgColor,
				KnobColor: textColor,
				Width:     width,
				Height:    n.Height,
				Hidden:    hidden,
			}

		case NodeTouchButton:
			w = &TouchButton{
				Text:       textFor(n.TextKey),
				HitSize:    n.TouchHitSize,
				OnClick:    opts.OnClick[n.ID],
				Font:       font,
				Effects:    textFX,
				TextColor:  textColor,
				Background: bgColor,
				FocusOrder: n.FocusOrder,
				Width:      width,
				Height:     n.Height,
				Hidden:     hidden,
			}

		case NodeProgressBar:
			var fillColor core.Color
			if n.FillColor != "" {
				c, err := csscolor.Parse(n.FillColor)
				if err != nil {
					return nil, fmt.Errorf("gameui: node %q fillColor: %w", n.ID, err)
				}
				fillColor = c
			}
			w = &ProgressBar{
				Value:      n.Value,
				Min:        n.Min,
				Max:        n.Max,
				Label:      textFor(n.TextKey),
				Variation:  n.Variation,
				FillColor:  fillColor,
				TrackColor: bgColor,
				TextColor:  textColor,
				Font:       font,
				Effects:    textFX,
				Width:      width,
				Height:     n.Height,
				Hidden:     hidden,
			}

		case NodeSlider:
			w = &Slider{
				Label:        textFor(n.TextKey),
				Variation:    n.Variation,
				Min:          n.Min,
				Max:          n.Max,
				Value:        n.Value,
				Step:         n.Step,
				OnChange:     opts.OnChange[n.ID],
				Font:         font,
				Effects:      textFX,
				TextColor:    textColor,
				Background:   bgColor,
				FocusOrder:   n.FocusOrder,
				TouchHitSize: n.TouchHitSize,
				Width:        width,
				Height:       n.Height,
				Hidden:       hidden,
			}

		case NodeSpinBox:
			var onChange func(float64)
			if fn := opts.OnChange[n.ID]; fn != nil {
				onChange = func(v float64) { fn(float32(v)) }
			}
			w = &SpinBox{
				Value:        float64(n.Value),
				Min:          float64(n.Min),
				Max:          float64(n.Max),
				Step:         float64(n.Step),
				Precision:    n.Precision,
				Prefix:       n.Prefix,
				Suffix:       n.Suffix,
				Editable:     clonePtrVal(n.Editable),
				OnChange:     onChange,
				Variation:    n.Variation,
				Font:         font,
				Effects:      textFX,
				TextColor:    textColor,
				Background:   bgColor,
				CornerRadius: n.CornerRadius,
				Padding:      pad,
				FocusOrder:   n.FocusOrder,
				Width:        width,
				Height:       n.Height,
				Hidden:       hidden,
			}

		case NodeColorButton:
			w = &ColorButton{
				Color:        bgColor,
				Text:         textFor(n.TextKey),
				ShowAlpha:    n.ShowAlpha,
				ShowHex:      n.ShowHex,
				OnClick:      opts.OnClick[n.ID],
				Variation:    n.Variation,
				Font:         font,
				Effects:      textFX,
				TextColor:    textColor,
				CornerRadius: n.CornerRadius,
				Padding:      pad,
				FocusOrder:   n.FocusOrder,
				TouchHitSize: n.TouchHitSize,
				Width:        width,
				Height:       n.Height,
				Hidden:       hidden,
			}

		case NodeToggle:
			style, _ := ParseToggleStyle(n.Style)
			tog := &Toggle{
				Label:        textFor(n.TextKey),
				Variation:    n.Variation,
				Checked:      n.Checked,
				Style:        style,
				Font:         font,
				Effects:      textFX,
				TextColor:    textColor,
				Background:   bgColor,
				FocusOrder:   n.FocusOrder,
				TouchHitSize: n.TouchHitSize,
				Width:        width,
				Height:       n.Height,
				Hidden:       hidden,
			}
			entry := &screenToggleEntry{
				id:       n.ID,
				group:    n.Group,
				widget:   tog,
				onToggle: opts.OnToggle[n.ID],
			}
			built.toggles[n.ID] = entry
			if n.Group != "" {
				built.toggleGroups[n.Group] = append(built.toggleGroups[n.Group], entry)
				tog.OnChange = func(checked bool) {
					if !checked {
						tog.Checked = true
						return
					}
					var cleared []*screenToggleEntry
					for _, peer := range built.toggleGroups[entry.group] {
						if peer == entry || !peer.widget.Checked {
							continue
						}
						peer.widget.Checked = false
						cleared = append(cleared, peer)
					}
					for _, peer := range cleared {
						if peer.onToggle != nil {
							peer.onToggle(false)
						}
					}
					if entry.onToggle != nil && entry.widget.Checked {
						entry.onToggle(true)
					}
				}
			} else {
				tog.OnChange = entry.onToggle
			}
			w = tog

		case NodeTextField:
			kb, _ := ParseKeyboardKind(n.Keyboard)
			var onSubmit func(string)
			if opts.OnSubmit != nil {
				if n.OnSubmit != "" {
					onSubmit = opts.OnSubmit[n.OnSubmit]
				}
				if onSubmit == nil {
					onSubmit = opts.OnSubmit[n.ID]
				}
			}
			w = &TextField{
				Placeholder:  textFor(n.PlaceholderKey),
				Variation:    n.Variation,
				MaxLength:    n.MaxLength,
				Keyboard:     kb,
				Secret:       n.Secret,
				Filter:       FilterPrintable,
				OnSubmit:     onSubmit,
				TestID:       n.ID,
				Font:         font,
				Effects:      textFX,
				TextColor:    textColor,
				Background:   bgColor,
				CornerRadius: n.CornerRadius,
				Padding:      pad,
				FocusOrder:   n.FocusOrder,
				Width:        width,
				Height:       n.Height,
				Hidden:       hidden,
			}

		case NodeList:
			dir, _ := ParseScrollDirection(n.Direction)
			sl := &ScrollList{
				Direction:    dir,
				Columns:      n.Columns,
				ItemHeight:   n.ItemHeight,
				ItemWidth:    n.ItemWidth,
				Spacing:      n.Spacing,
				Padding:      pad,
				Loop:         n.Loop,
				Selected:     -1,
				Variation:    n.Variation,
				Background:   bgColor,
				CornerRadius: n.CornerRadius,
				FocusOrder:   n.FocusOrder,
				Width:        width,
				Height:       n.Height,
				Hidden:       hidden,
			}
			if n.Item != "" {
				built.listItems[n.ID] = n.Item
				if itemDoc := built.Doc.itemDocs[n.Item]; itemDoc != nil {
					sl.NewItem = func() Widget {
						return buildListItemInstance(itemDoc, built.buildOpts)
					}
				}
			}
			w = sl

		case NodeCustom:
			var impl CustomWidget
			if fn := opts.Custom[n.Kind]; fn != nil {
				impl = fn(n)
			}
			w = &Custom{
				Impl:       impl,
				Width:      width,
				Height:     n.Height,
				Hidden:     hidden,
				FocusOrder: n.FocusOrder,
			}

		case NodeViewport3D:
			vp, err := buildSubViewport3DNode(n, width, bgColor, hidden, opts)
			if err != nil {
				return nil, err
			}
			w = vp
		}

		if n.PointerFilter != "" {
			pf, ok := parseStrictPointerFilter(n.PointerFilter)
			if !ok {
				return nil, loaderr.Errorf("nodes.%s.pointerFilter", "use stop, pass, or ignore", "gameui: node %q has unknown pointerFilter %q", n.ID, n.PointerFilter)
			}
			setWidgetPointerFilter(w, pf)
		}
		if n.TooltipKey != "" {
			setWidgetTooltipText(w, textFor(n.TooltipKey))
		}
		if n.Material != nil {
			mat, err := buildScreenMaterial(n.ID, n.Material, opts)
			if err != nil {
				return nil, err
			}
			setWidgetMaterial(w, mat)
		}
		if n.Backdrop != nil {
			eff, err := buildScreenBackdrop(n.ID, n.Backdrop)
			if err != nil {
				return nil, err
			}
			setWidgetBackdrop(w, eff)
		}

		if tr := WidgetTransform(w); tr != nil {
			if n.Alpha != nil {
				tr.SetAlpha(*n.Alpha)
			}
			if n.ScaleX != nil {
				tr.SetScaleX(*n.ScaleX)
			}
			if n.ScaleY != nil {
				tr.SetScaleY(*n.ScaleY)
			}
			tr.Rotation = n.Rotation
			if n.Pivot != nil {
				tr.SetPivot(n.Pivot.X, n.Pivot.Y)
			}
		}

		built.Nodes[n.ID] = w
		built.recordByID[n.ID] = len(built.records)
		built.records = append(built.records, builtNodeRecord{
			doc:            n,
			widget:         w,
			effectiveClass: effClasses,
			deviceHidden:   hidden,
			parentCanvas:   parentCanvas,
			itemIndex:      itemIndex,
			nodePrompts:    nodePrompts,
			baseBG:         bgColor,
			baseTextColor:  textColor,
		})
		if n.FocusOrder > 0 && isFocusableKind(n.Type) {
			fw := w
			if tb, ok := w.(*Tabs); ok {
				if btn := tb.TabButton(tb.effectiveSelected()); btn != nil {
					fw = btn
				}
			}
			focusEntries = append(focusEntries, focusEntry{order: n.FocusOrder, widget: fw})
		}
		return w, nil
	}

	for _, node := range doc.Nodes {
		if node.Type == NodeControllerReconnect {
			continue
		}
		itemIdx := len(canvas.Items)
		w, err := buildNode(node, deviceClassFilter{}, canvas, itemIdx)
		if err != nil {
			return nil, err
		}
		canvas.Items = append(canvas.Items, makeAnchoredItem(node, w))
	}

	if len(built.prompts) > 0 {
		tracker := opts.DeviceTracker
		if tracker == nil {
			tracker = input.NewDeviceTracker(nil, input.DeviceKeyboard)
		}
		canvas.beforeLayout = func() {
			for _, prompt := range built.prompts {
				prompt.refresh(opts, tracker)
			}
		}
	}

	root := NewRoot(canvas)
	root.Theme = &th
	root.Viewport = &vp
	root.DeviceTracker = opts.DeviceTracker
	root.Locale = opts.Locale

	nav := NewSpatialNavigator(root)
	slices.SortFunc(focusEntries, func(a, b focusEntry) int {
		return a.order - b.order
	})
	if len(focusEntries) > 0 {
		built.FocusOrder = make([]Widget, len(focusEntries))
		for i, fe := range focusEntries {
			built.FocusOrder[i] = fe.widget
		}
		if len(focusEntries) > 1 {
			for i, fe := range focusEntries {
				prev := focusEntries[(i-1+len(focusEntries))%len(focusEntries)].widget
				next := focusEntries[(i+1)%len(focusEntries)].widget
				nav.SetOverrides(fe.widget, NavOverrides{
					Up:   prev,
					Down: next,
				})
			}
		}
	}

	built.Root = root
	built.Navigator = nav
	if opts.Bindings != nil {
		if err := built.ApplyBindings(opts.Bindings); err != nil {
			return nil, err
		}
	}
	if opts.Animations != nil && len(doc.Animations) > 0 {
		for _, name := range slices.Sorted(maps.Keys(doc.Animations)) {
			clip, err := opts.Animations(built, name, doc.Animations[name])
			if err != nil {
				return nil, fmt.Errorf("gameui: screen animation %q (%s): %w", name, doc.Animations[name], err)
			}
			if clip != nil {
				built.SetAnimation(name, clip)
			}
		}
	}
	built.initStates()
	return built, nil
}

func isPassThroughContainer(n ScreenNodeDoc) bool {
	var off ScreenOffsetDoc
	if n.Offset != nil {
		off = *n.Offset
	}
	return n.Type == NodeContainer && n.Width == 0 && n.Height == 0 && (n.Anchor == "" || n.Anchor == AnchorFill) && off == (ScreenOffsetDoc{})
}

func validateScreenCallbacks(doc *ScreenDoc, opts ScreenBuildOptions) error {
	if opts.IgnoreUnknownCallbacks || (len(opts.OnClick) == 0 && len(opts.OnChange) == 0 && len(opts.OnToggle) == 0 && len(opts.OnSubmit) == 0 && len(opts.OnLink) == 0) {
		return nil
	}
	nodeTypes := make(map[string]ScreenNodeType)
	clickIDs := make(map[string]bool)
	changeIDs := make(map[string]bool)
	toggleIDs := make(map[string]bool)
	linkIDs := make(map[string]bool)
	submitIDs := make(map[string]bool)
	submitFallback := make(map[string]string)

	var collect func(nodes []ScreenNodeDoc)
	collect = func(nodes []ScreenNodeDoc) {
		for _, n := range nodes {
			nodeTypes[n.ID] = n.Type
			switch n.Type {
			case NodeButton, NodeTouchButton, NodeColorButton:
				clickIDs[n.ID] = true
			case NodeSlider, NodeSpinBox:
				changeIDs[n.ID] = true
			case NodeToggle:
				toggleIDs[n.ID] = true
			case NodeRichLabel:
				linkIDs[n.ID] = true
			case NodeTextField:
				if n.OnSubmit != "" {
					submitIDs[n.OnSubmit] = true
					if n.OnSubmit != n.ID {
						submitFallback[n.ID] = n.OnSubmit
					}
				} else {
					submitIDs[n.ID] = true
				}
			}
			if len(n.Children) > 0 {
				collect(n.Children)
			}
			if n.Child != nil {
				collect([]ScreenNodeDoc{*n.Child})
			}
			for _, td := range n.Tabs {
				if td.Child != nil {
					collect([]ScreenNodeDoc{*td.Child})
				}
			}
		}
	}
	collect(doc.Nodes)

	checkSimpleMap := func(mapName string, keys []string, allowed map[string]bool, verb, targetKind string) error {
		if len(keys) == 0 {
			return nil
		}
		valid := slices.Sorted(maps.Keys(allowed))
		emptyDesc := fmt.Sprintf("screen has no %s nodes", targetKind)
		for _, id := range keys {
			if allowed[id] {
				continue
			}
			var problem string
			if nt, ok := nodeTypes[id]; ok {
				problem = fmt.Sprintf("gameui: %s key %q names a %s node, which does not accept %s callbacks", mapName, id, nt, verb)
			} else {
				problem = fmt.Sprintf("gameui: %s key %q names no node in screen", mapName, id)
			}
			return callbackLoadError(mapName, id, problem, targetKind+" node ID", emptyDesc, valid)
		}
		return nil
	}

	if len(opts.OnClick) > 0 {
		if err := checkSimpleMap("OnClick", slices.Sorted(maps.Keys(opts.OnClick)), clickIDs, "click", "button or touch_button"); err != nil {
			return err
		}
	}
	if len(opts.OnChange) > 0 {
		if err := checkSimpleMap("OnChange", slices.Sorted(maps.Keys(opts.OnChange)), changeIDs, "change", "slider"); err != nil {
			return err
		}
	}
	if len(opts.OnToggle) > 0 {
		if err := checkSimpleMap("OnToggle", slices.Sorted(maps.Keys(opts.OnToggle)), toggleIDs, "toggle", "toggle"); err != nil {
			return err
		}
	}
	if len(opts.OnLink) > 0 {
		if err := checkSimpleMap("OnLink", slices.Sorted(maps.Keys(opts.OnLink)), linkIDs, "link", "rich_label"); err != nil {
			return err
		}
	}

	if len(opts.OnSubmit) > 0 {
		valid := slices.Sorted(maps.Keys(submitIDs))
		for _, id := range slices.Sorted(maps.Keys(opts.OnSubmit)) {
			if submitIDs[id] {
				continue
			}
			if primary, ok := submitFallback[id]; ok {
				if opts.OnSubmit[primary] == nil {
					continue
				}
				problem := fmt.Sprintf("gameui: OnSubmit key %q is shadowed by text_field %q explicit onSubmit callback ID %q", id, id, primary)
				return callbackLoadError("OnSubmit", id, problem, "text_field callback ID", "screen has no text_field nodes", valid)
			}
			var problem string
			if nt, ok := nodeTypes[id]; ok {
				problem = fmt.Sprintf("gameui: OnSubmit key %q names a %s node, which does not accept submit callbacks", id, nt)
			} else {
				problem = fmt.Sprintf("gameui: OnSubmit key %q names no text_field callback in screen", id)
			}
			return callbackLoadError("OnSubmit", id, problem, "text_field callback ID", "screen has no text_field nodes", valid)
		}
	}

	return nil
}

func validateScreenCustomKinds(doc *ScreenDoc, opts ScreenBuildOptions) error {
	if doc == nil || opts.IgnoreUnknownCustom {
		return nil
	}
	var validKinds []string
	validCached := false
	getValidKinds := func() []string {
		if validCached {
			return validKinds
		}
		validCached = true
		for k, fn := range opts.Custom {
			if fn != nil {
				validKinds = append(validKinds, k)
			}
		}
		slices.Sort(validKinds)
		return validKinds
	}
	var checkNodes func(nodes []ScreenNodeDoc) error
	checkNodes = func(nodes []ScreenNodeDoc) error {
		for _, n := range nodes {
			if n.Type == NodeCustom && opts.Custom[n.Kind] == nil {
				valid := getValidKinds()
				var expected, fix string
				if len(valid) > 0 {
					listed := formatCallbackIDs(valid)
					expected = "one of " + listed
					fix = fmt.Sprintf("register %q in ScreenBuildOptions.Custom (registered: %s)", n.Kind, listed)
				} else {
					expected = "a builder in ScreenBuildOptions.Custom"
					fix = fmt.Sprintf("register %q in ScreenBuildOptions.Custom", n.Kind)
				}
				return &loaderr.Error{
					Field:    loaderr.Path("Custom", n.Kind),
					Problem:  fmt.Sprintf("gameui: custom node %q uses unregistered kind %q", n.ID, n.Kind),
					Expected: expected,
					Fix:      fix,
				}
			}
			if len(n.Children) > 0 {
				if err := checkNodes(n.Children); err != nil {
					return err
				}
			}
			if n.Child != nil {
				if err := checkNodes([]ScreenNodeDoc{*n.Child}); err != nil {
					return err
				}
			}
			for _, td := range n.Tabs {
				if td.Child != nil {
					if err := checkNodes([]ScreenNodeDoc{*td.Child}); err != nil {
						return err
					}
				}
			}
		}
		return nil
	}
	if err := checkNodes(doc.Nodes); err != nil {
		return err
	}
	for _, itemPath := range slices.Sorted(maps.Keys(doc.itemDocs)) {
		if itemDoc := doc.itemDocs[itemPath]; itemDoc != nil {
			if err := checkNodes(itemDoc.Nodes); err != nil {
				return err
			}
		}
	}
	return nil
}

func callbackLoadError(mapName, key, problem, kindDesc, emptyDesc string, valid []string) *loaderr.Error {
	var expected, fix string
	if len(valid) > 0 {
		listed := formatCallbackIDs(valid)
		expected = "one of " + listed
		fix = fmt.Sprintf("use a valid %s (%s), or set ScreenBuildOptions.IgnoreUnknownCallbacks", kindDesc, listed)
	} else {
		expected = fmt.Sprintf("no %s entries (%s)", mapName, emptyDesc)
		fix = fmt.Sprintf("remove %s entries or set ScreenBuildOptions.IgnoreUnknownCallbacks", mapName)
	}
	return &loaderr.Error{
		Field:    loaderr.Path(mapName, key),
		Problem:  problem,
		Expected: expected,
		Fix:      fix,
	}
}

func formatCallbackIDs(ids []string) string {
	quoted := make([]string, len(ids))
	for i, id := range ids {
		quoted[i] = strconv.Quote(id)
	}
	return strings.Join(quoted, ", ")
}
func makeAnchoredItem(n ScreenNodeDoc, w Widget) AnchoredItem {
	var off ScreenOffsetDoc
	if n.Offset != nil {
		off = *n.Offset
	}
	return AnchoredItem{
		ID:          n.ID,
		Widget:      w,
		Anchor:      n.EffectiveAnchor(),
		Offset:      off,
		SafeArea:    n.KeepInSafeArea(),
		SizeMode:    n.SizeMode,
		FixedWidth:  n.Width,
		FixedHeight: n.Height,
		PassThrough: isPassThroughContainer(n),
	}
}

func isFocusableKind(t ScreenNodeType) bool {
	return t == NodeButton || t == NodeTouchButton || t == NodeColorButton || t == NodeRichLabel || t == NodeTextField || t == NodeSlider || t == NodeSpinBox || t == NodeToggle || t == NodeList || t == NodeScroll || t == NodeTabs || t == NodeSplitContainer || t == NodeCustom || t == NodeViewport3D
}

// deviceClassFilter distinguishes an unrestricted node (restricted == false, shown on all devices)
// from a restricted node whose effective allowed set may be empty (restricted == true, len(allowed) == 0,
// produced when a child's deviceClasses do not overlap its parent's, shown on no device).
type deviceClassFilter struct {
	restricted bool
	allowed    []DeviceClass
}

func intersectDeviceClasses(parent deviceClassFilter, child []DeviceClass) deviceClassFilter {
	if !parent.restricted {
		if len(child) == 0 {
			return deviceClassFilter{}
		}
		return deviceClassFilter{restricted: true, allowed: slices.Clone(child)}
	}
	if len(child) == 0 {
		return deviceClassFilter{restricted: true, allowed: slices.Clone(parent.allowed)}
	}
	var out []DeviceClass
	for _, c := range child {
		if slices.Contains(parent.allowed, c) {
			out = append(out, c)
		}
	}
	return deviceClassFilter{restricted: true, allowed: out}
}

func (f deviceClassFilter) isEmpty() bool {
	return f.restricted && len(f.allowed) == 0
}

func (f deviceClassFilter) matches(current DeviceClass) bool {
	if !f.restricted {
		return true
	}
	if len(f.allowed) == 0 {
		return false
	}
	if current == "" {
		return true
	}
	return slices.Contains(f.allowed, current)
}

func setWidgetHidden(w Widget, hidden bool) {
	switch v := w.(type) {
	case *VBox:
		v.Hidden = hidden
	case *HBox:
		v.Hidden = hidden
	case *Panel:
		v.Hidden = hidden
	case *Label:
		v.Hidden = hidden
	case *RichLabel:
		v.Hidden = hidden
	case *Button:
		v.Hidden = hidden
	case *Toggle:
		v.Hidden = hidden
	case *Slider:
		v.Hidden = hidden
	case *ProgressBar:
		v.Hidden = hidden
	case *Spacer:
		v.Hidden = hidden
	case *List:
		v.Hidden = hidden
	case *ScrollList:
		v.Hidden = hidden
	case *ColorRect:
		v.Hidden = hidden
	case *SpriteRow:
		v.Hidden = hidden
	case *Image:
		v.Hidden = hidden
	case *ImageProgress:
		v.Hidden = hidden
	case *TouchStick:
		v.Hidden = hidden
	case *TouchButton:
		v.Hidden = hidden
	case *TextField:
		v.Hidden = hidden
	case *TextArea:
		v.Hidden = hidden
	case *Grid:
		v.Hidden = hidden
	case *Flow:
		v.Hidden = hidden
	case *AspectBox:
		v.Hidden = hidden
	case *Scroll:
		v.Hidden = hidden
	case *Tabs:
		v.Hidden = hidden
	case *ScreenCanvas:
		v.Hidden = hidden
	case *Custom:
		v.Hidden = hidden
	case *CustomContainer:
		v.Hidden = hidden
	case *SubViewport3D:
		v.Hidden = hidden
	case *SplitContainer:
		v.Hidden = hidden
	case *Tree:
		v.Hidden = hidden
	case *SpinBox:
		v.Hidden = hidden
	case *ColorPicker:
		v.Hidden = hidden
	case *ColorButton:
		v.Hidden = hidden
	}
}

func widgetHidden(w Widget) bool {
	switch v := w.(type) {
	case *VBox:
		return v.Hidden
	case *HBox:
		return v.Hidden
	case *Panel:
		return v.Hidden
	case *Label:
		return v.Hidden
	case *RichLabel:
		return v.Hidden
	case *Button:
		return v.Hidden
	case *Toggle:
		return v.Hidden
	case *Slider:
		return v.Hidden
	case *ProgressBar:
		return v.Hidden
	case *Spacer:
		return v.Hidden
	case *List:
		return v.Hidden
	case *ScrollList:
		return v.Hidden
	case *ColorRect:
		return v.Hidden
	case *SpriteRow:
		return v.Hidden
	case *Image:
		return v.Hidden
	case *ImageProgress:
		return v.Hidden
	case *TouchStick:
		return v.Hidden
	case *TouchButton:
		return v.Hidden
	case *TextField:
		return v.Hidden
	case *TextArea:
		return v.Hidden
	case *Grid:
		return v.Hidden
	case *Flow:
		return v.Hidden
	case *AspectBox:
		return v.Hidden
	case *Scroll:
		return v.Hidden
	case *Tabs:
		return v.Hidden
	case *ScreenCanvas:
		return v.Hidden
	case *Custom:
		return v.Hidden
	case *CustomContainer:
		return v.Hidden
	case *SubViewport3D:
		return v.Hidden
	case *SplitContainer:
		return v.Hidden
	case *Tree:
		return v.Hidden
	case *SpinBox:
		return v.Hidden
	case *ColorPicker:
		return v.Hidden
	case *ColorButton:
		return v.Hidden
	default:
		return false
	}
}
