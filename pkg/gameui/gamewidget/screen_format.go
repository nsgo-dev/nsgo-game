package gamewidget

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

// ScreenMinVersion is the oldest *.screen.yaml schema version this package reads and writes (1).
const ScreenMinVersion = 1

// ScreenFormatVersion is the newest *.screen.yaml schema version this package reads and writes (2).
// Version 2 adds reusable screen fragment instances (ScreenNodeDoc.Screen and ScreenNodeDoc.Overrides).
const ScreenFormatVersion = 2

// ScreenSchemaURL is where the JSON Schema of version 1 screen documents is published.
// EncodeScreen writes it in a yaml-language-server comment on the first line of version 1 documents so editors and AI tools validate and complete screen files as they are written.
const ScreenSchemaURL = "https://nsgo.games/schemas/screen.v1.json"

// ScreenSchemaComment is the first line EncodeScreen writes for version 1 documents: a YAML comment pointing a YAML language server at ScreenSchemaURL. ParseScreen ignores it like any other comment.
const ScreenSchemaComment = "# yaml-language-server: $schema=" + ScreenSchemaURL

// ScreenSchemaURLV2 is where the JSON Schema of version 2 screen documents is published.
const ScreenSchemaURLV2 = "https://nsgo.games/schemas/screen.v2.json"

// ScreenSchemaCommentV2 is the first line EncodeScreen writes for version 2 documents: a YAML comment pointing a YAML language server at ScreenSchemaURLV2. ParseScreen ignores it like any other comment.
const ScreenSchemaCommentV2 = "# yaml-language-server: $schema=" + ScreenSchemaURLV2

// ScreenSchemaCommentFor returns the YAML language server schema comment EncodeScreen writes for version:
// ScreenSchemaComment for version 1 and ScreenSchemaCommentV2 for version 2.
func ScreenSchemaCommentFor(version int) string {
	if version >= 2 {
		return ScreenSchemaCommentV2
	}
	return ScreenSchemaComment
}

// ScreenNodeType identifies the widget or container kind of a ScreenNodeDoc.
type ScreenNodeType string

const (
	// NodeVBox stacks children vertically.
	NodeVBox ScreenNodeType = "vbox"
	// NodeHBox arranges children horizontally.
	NodeHBox ScreenNodeType = "hbox"
	// NodeGrid arranges children into a fixed-column row-major grid.
	NodeGrid ScreenNodeType = "grid"
	// NodeFlow wraps children horizontally or vertically into lines.
	NodeFlow ScreenNodeType = "flow"
	// NodeAspectBox keeps a single child at a fixed width/height ratio.
	NodeAspectBox ScreenNodeType = "aspect_box"
	// NodeScroll clips and scrolls a single child vertically, horizontally, or both.
	NodeScroll ScreenNodeType = "scroll"
	// NodeTabs displays a focusable horizontal tab bar above the selected tab's child page.
	NodeTabs ScreenNodeType = "tabs"
	// NodeLabel displays localized non-interactive text.
	NodeLabel ScreenNodeType = "label"
	// NodeButton displays a focusable, clickable button.
	NodeButton ScreenNodeType = "button"
	// NodeRichLabel displays localized rich-text markup whose [link=id]...[/link] spans report their link ID when activated.
	NodeRichLabel ScreenNodeType = "rich_label"
	// NodeSpriteRow displays a horizontal row of repeated sprite icons (such as health hearts).
	NodeSpriteRow ScreenNodeType = "sprite_row"
	// NodeColorRect draws a filled rectangle (such as a modal dim backdrop or HUD plate).
	NodeColorRect ScreenNodeType = "color_rect"
	// NodeTouchStick displays an on-screen virtual thumbstick for touch devices.
	NodeTouchStick ScreenNodeType = "touch_stick"
	// NodeTouchButton displays an on-screen circular/rounded touch action button.
	NodeTouchButton ScreenNodeType = "touch_button"
	// NodeContainer groups child nodes with optional device-class filtering or anchored sub-bounds.
	NodeContainer ScreenNodeType = "container"
	// NodeImageProgress displays a read-only progress meter built from layered under/progress/over images with a directional or radial fill.
	NodeImageProgress ScreenNodeType = "image_progress"
	// NodeControllerReconnect declares the screen's native controller-reconnect overlay.
	NodeControllerReconnect ScreenNodeType = "controller_reconnect"
	// NodePrompt displays the current binding for an input action.
	NodePrompt ScreenNodeType = "prompt"
	// NodeActionBar displays an ordered row of prompts for this screen's actions.
	NodeActionBar ScreenNodeType = "action_bar"
	// NodeTextField displays a themed, focusable text entry field backed by native input.
	NodeTextField ScreenNodeType = "text_field"
	// NodeImage displays a sprite image or atlas frame stretched (simple), nine-sliced (nine_slice), or tiled (tile).
	NodeImage ScreenNodeType = "image"
	// NodeProgressBar displays a read-only flat progress bar in [min, max].
	NodeProgressBar ScreenNodeType = "progress_bar"
	// NodeSlider displays a focusable horizontal value slider in [min, max].
	NodeSlider ScreenNodeType = "slider"
	// NodeToggle displays a focusable checkbox or switch boolean control, optionally in a radio group.
	NodeToggle ScreenNodeType = "toggle"
	// NodeList displays a virtualized scrolling list or grid whose rows are instantiated from an item screen fragment.
	NodeList ScreenNodeType = "list"
	// NodeCustom mounts a game-registered CustomWidget built by ScreenBuildOptions.Custom[Kind].
	NodeCustom ScreenNodeType = "custom"
	// NodeViewport3D embeds a bounded live 3D SubViewport3D (hardware GPU or software fallback) with optional camera preset and turntable/orbit controls.
	NodeViewport3D ScreenNodeType = "viewport3d"
	// NodeSplitContainer arranges up to two child panes separated by a draggable divider grabber.
	NodeSplitContainer ScreenNodeType = "split_container"
	// NodeSpinBox displays a focusable numeric stepper with -/+ buttons and optional keyboard entry.
	NodeSpinBox ScreenNodeType = "spin_box"
	// NodeColorButton displays a focusable color swatch trigger that opens an interactive ColorPicker popup.
	NodeColorButton ScreenNodeType = "color_button"
)

// ImageScale selects how an image screen node fills its laid-out bounds.
type ImageScale string

const (
	// ImageScaleSimple stretches the image or frame to fill the node's bounds (the default when omitted).
	ImageScaleSimple ImageScale = "simple"
	// ImageScaleNineSlice keeps corners unscaled using the frame's nine-slice insets and stretches edges and center.
	ImageScaleNineSlice ImageScale = "nine_slice"
	// ImageScaleTile repeats the image or frame at its natural size across the node's bounds, clipping the final row and column.
	ImageScaleTile ImageScale = "tile"
	// ImageScaleKeepAspect scales uniformly to fit inside the node's bounds preserving aspect ratio, anchored at top-left.
	ImageScaleKeepAspect ImageScale = "keep_aspect"
	// ImageScaleKeepAspectCentered scales uniformly to fit inside the node's bounds preserving aspect ratio, centered.
	ImageScaleKeepAspectCentered ImageScale = "keep_aspect_centered"
	// ImageScaleKeepAspectCovered scales uniformly to cover the node's bounds preserving aspect ratio, centered and clipped to bounds.
	ImageScaleKeepAspectCovered ImageScale = "keep_aspect_covered"
)

// ScreenAnchor positions a node against one of nine reference points or fills its parent bounds.
type ScreenAnchor string

const (
	AnchorTopLeft      ScreenAnchor = "top_left"
	AnchorTopCenter    ScreenAnchor = "top_center"
	AnchorTopRight     ScreenAnchor = "top_right"
	AnchorCenterLeft   ScreenAnchor = "center_left"
	AnchorCenter       ScreenAnchor = "center"
	AnchorCenterRight  ScreenAnchor = "center_right"
	AnchorBottomLeft   ScreenAnchor = "bottom_left"
	AnchorBottomCenter ScreenAnchor = "bottom_center"
	AnchorBottomRight  ScreenAnchor = "bottom_right"
	AnchorFill         ScreenAnchor = "fill"
)

// DeviceClass identifies a target device form factor for conditional visibility and reference layout checks.
type DeviceClass string

const (
	DevicePhone     DeviceClass = "phone"
	DeviceTablet    DeviceClass = "tablet"
	DeviceDesktop   DeviceClass = "desktop"
	DeviceUltrawide DeviceClass = "ultrawide"
)

// SizeMode controls whether a node uses a fixed width or sizes horizontally to fit localized text.
type SizeMode string

const (
	// SizeFixed keeps the node's declared Width (the default when omitted).
	SizeFixed SizeMode = "fixed"
	// SizeFitText expands or contracts width to fit the node's localized text plus horizontal padding.
	SizeFitText SizeMode = "fit_text"
)

// ScreenScaleMode selects the Viewport scaling behavior for a screen file.
type ScreenScaleMode string

const (
	// ScreenScaleFit uniformly scales the design canvas to fit inside the window (default).
	ScreenScaleFit ScreenScaleMode = "fit"
	// ScreenScaleFill uniformly scales the design canvas to cover the window.
	ScreenScaleFill ScreenScaleMode = "fill"
	// ScreenScaleStretch scales X and Y independently to fill the window.
	ScreenScaleStretch ScreenScaleMode = "stretch"
	// ScreenScaleInteger uniformly scales by the largest integer factor >= 1 that fits.
	ScreenScaleInteger ScreenScaleMode = "integer"
	// ScreenScaleExpand scales uniformly on the tighter axis and expands the virtual canvas along the wider axis to fill the window.
	ScreenScaleExpand ScreenScaleMode = "expand"
)

// ScreenOrientation declares which display orientations a screen is designed for.
type ScreenOrientation string

const (
	// ScreenOrientationAny means the screen adapts to both landscape and portrait viewports (the default when omitted).
	ScreenOrientationAny ScreenOrientation = "any"
	// ScreenOrientationLandscape marks a landscape-only screen; CheckScreen checks landscape reference profiles and skips portrait ones.
	ScreenOrientationLandscape ScreenOrientation = "landscape"
	// ScreenOrientationPortrait marks a portrait-only screen; CheckScreen checks portrait reference profiles and skips landscape ones.
	ScreenOrientationPortrait ScreenOrientation = "portrait"
)

// ScreenDoc is the root of a versioned *.screen.yaml HUD or menu screen definition.
type ScreenDoc struct {
	// Version is the schema version (ScreenMinVersion 1, or ScreenFormatVersion 2 for reusable screen fragments and overrides).
	Version int `yaml:"version" schema:"required"`
	// UID is an optional stable ID for the screen file, kept across renames by game index and game mv.
	UID string `yaml:"uid,omitempty"`
	// Name is the screen's human-readable name (for example "hud" or "pause").
	Name string `yaml:"name,omitempty"`
	// DesignWidth is the authored reference canvas width in virtual points (for example 640).
	DesignWidth float32 `yaml:"designWidth" schema:"required,exclusiveMinimum=0"`
	// DesignHeight is the authored reference canvas height in virtual points (for example 360).
	DesignHeight float32 `yaml:"designHeight" schema:"required,exclusiveMinimum=0"`
	// ScaleMode controls how the screen scales to different window sizes: fit (default), fill, stretch, integer, or expand.
	ScaleMode ScreenScaleMode `yaml:"scaleMode,omitempty" schema:"enum=fit|fill|stretch|integer|expand"`
	// Orientation declares which display orientations the screen supports: any (default when omitted), landscape, or portrait.
	Orientation ScreenOrientation `yaml:"orientation,omitempty" schema:"enum=any|landscape|portrait"`
	// Theme is an optional project-relative path to the *.theme.yaml the screen draws with (such as themes/forest.theme.yaml), followed by refs and game mv. BuildScreen loads it through ScreenBuildOptions.Themes; instanced fragments and list items draw with the theme of the screen that instances them.
	Theme string `yaml:"theme,omitempty"`
	// Animations maps named screen animation clips (such as "reward_in") to project-relative *.animation.yaml paths, followed by refs and game mv.
	Animations map[string]string `yaml:"animations,omitempty"`
	// Nodes are the top-level UI nodes of the screen. Canvas widgets render in slice order.
	Nodes []ScreenNodeDoc `yaml:"nodes,omitempty"`

	// resolved marks a self-contained copy returned by ResolveScreen, whose instanced node IDs contain "/" prefixes.
	resolved bool
	// itemDocs maps each list node's item fragment path to its resolved ScreenDoc copy populated by ResolveScreen.
	itemDocs map[string]*ScreenDoc
}

// ScreenOffsetDoc is an offset from a node's anchor point in virtual points.
// For right and bottom anchors, positive X and Y values move inward away from that edge.
type ScreenOffsetDoc struct {
	// X is the horizontal offset in virtual points.
	X float32 `yaml:"x,omitempty"`
	// Y is the vertical offset in virtual points.
	Y float32 `yaml:"y,omitempty"`
}

// ScreenPaddingDoc holds inner padding in virtual points.
type ScreenPaddingDoc struct {
	// Top is the top inner padding in virtual points.
	Top float32 `yaml:"top,omitempty" schema:"minimum=0"`
	// Right is the right inner padding in virtual points.
	Right float32 `yaml:"right,omitempty" schema:"minimum=0"`
	// Bottom is the bottom inner padding in virtual points.
	Bottom float32 `yaml:"bottom,omitempty" schema:"minimum=0"`
	// Left is the left inner padding in virtual points.
	Left float32 `yaml:"left,omitempty" schema:"minimum=0"`
}

// Edges converts p into core.Edges (returning zero edges when p is nil).
func (p *ScreenPaddingDoc) Edges() core.Edges {
	if p == nil {
		return core.Edges{}
	}
	return core.Edges{
		Top:    core.Points(p.Top),
		Right:  core.Points(p.Right),
		Bottom: core.Points(p.Bottom),
		Left:   core.Points(p.Left),
	}
}

// ScreenNodeOverride replaces visual, sizing, text, sprite, color, transform, and device-class fields
// on a node inside an instanced screen fragment (ScreenNodeDoc.Overrides).
// Any nil field keeps the instanced node's value; structural fields (id, type, screen, overrides, children) cannot be overridden.
type ScreenNodeOverride struct {
	// SizeMode overrides whether width is fixed ("fixed") or sizes to fit localized text ("fit_text") on label and button nodes.
	SizeMode *SizeMode `yaml:"sizeMode,omitempty" schema:"enum=fixed|fit_text"`
	// Width overrides the node's fixed width in virtual points (0 uses intrinsic or container-determined width).
	Width *float32 `yaml:"width,omitempty" schema:"minimum=0"`
	// Height overrides the node's fixed height in virtual points (0 uses intrinsic or container-determined height).
	Height *float32 `yaml:"height,omitempty" schema:"minimum=0"`
	// Padding overrides the node's inner padding in virtual points.
	Padding *ScreenPaddingDoc `yaml:"padding,omitempty"`
	// Spacing overrides the gap between children of a vbox, hbox, sprite_row, prompt, or action_bar in virtual points.
	Spacing *float32 `yaml:"spacing,omitempty" schema:"minimum=0"`
	// TextKey overrides the localization text key for label, button, touch_button, progress_bar, slider, and toggle nodes.
	TextKey *string `yaml:"textKey,omitempty"`
	// PlaceholderKey overrides the localization placeholder key for text_field nodes.
	PlaceholderKey *string `yaml:"placeholderKey,omitempty"`
	// Label overrides the localization caption key for prompt nodes.
	Label *string `yaml:"label,omitempty"`
	// TitleKey overrides the localization title key for controller_reconnect nodes.
	TitleKey *string `yaml:"titleKey,omitempty"`
	// MessageKey overrides the localization message key for controller_reconnect nodes.
	MessageKey *string `yaml:"messageKey,omitempty"`
	// FocusOrder overrides the explicit keyboard/gamepad focus order on focusable nodes.
	FocusOrder *int `yaml:"focusOrder,omitempty" schema:"minimum=0"`
	// TouchHitSize overrides the touch target diameter in virtual points for touch-interactive nodes.
	TouchHitSize *float32 `yaml:"touchHitSize,omitempty" schema:"minimum=0"`
	// DeviceClasses overrides which device classes show the node (an empty slice shows on all devices).
	DeviceClasses *[]DeviceClass `yaml:"deviceClasses,omitempty"`
	// Sprite overrides the project-relative path to a sprite image or atlas file for sprite_row and image nodes.
	Sprite *string `yaml:"sprite,omitempty"`
	// SpriteFrame overrides the frame name inside a sprite atlas for sprite_row and image nodes.
	SpriteFrame *string `yaml:"spriteFrame,omitempty"`
	// Scale overrides how an image node draws its sprite: simple, nine_slice, tile, keep_aspect, keep_aspect_centered, or keep_aspect_covered.
	Scale *ImageScale `yaml:"scale,omitempty" schema:"enum=simple|nine_slice|tile|keep_aspect|keep_aspect_centered|keep_aspect_covered"`
	// SpriteCount overrides the number of repeated icons in a sprite_row node.
	SpriteCount *int `yaml:"spriteCount,omitempty" schema:"minimum=0"`
	// Under overrides the image_progress background layer image path.
	Under *string `yaml:"under,omitempty"`
	// Progress overrides the image_progress fill layer image path.
	Progress *string `yaml:"progress,omitempty"`
	// Over overrides the image_progress foreground layer image path.
	Over *string `yaml:"over,omitempty"`
	// Min overrides the range lower bound on image_progress, progress_bar, and slider nodes.
	Min *float32 `yaml:"min,omitempty"`
	// Max overrides the range upper bound on image_progress, progress_bar, and slider nodes.
	Max *float32 `yaml:"max,omitempty"`
	// Step overrides the keyboard and gamepad step increment on slider nodes.
	Step *float32 `yaml:"step,omitempty" schema:"minimum=0"`
	// Value overrides the initial value on image_progress, progress_bar, and slider nodes.
	Value *float32 `yaml:"value,omitempty"`
	// FillColor overrides the CSS fill color string on progress_bar nodes.
	FillColor *string `yaml:"fillColor,omitempty"`
	// Style overrides the visual presentation of a toggle node: checkbox or switch.
	Style *string `yaml:"style,omitempty" schema:"enum=checkbox|switch"`
	// Variation overrides the theme variation a styled widget or container node draws with (an empty string uses the widget type's own style, or leaves a container unframed).
	Variation *string `yaml:"variation,omitempty"`
	// Checked overrides the initial checked state of a toggle node.
	Checked *bool `yaml:"checked,omitempty"`
	// Group overrides the radio group name of a toggle node.
	Group *string `yaml:"group,omitempty"`
	// FontSize overrides the text font size in virtual points.
	FontSize *float32 `yaml:"fontSize,omitempty" schema:"minimum=0"`
	// TextColor overrides the CSS color string for text or a thumbstick knob.
	TextColor *string `yaml:"textColor,omitempty"`
	// Outline overrides the text outline width in virtual points.
	Outline *float32 `yaml:"outline,omitempty" schema:"minimum=0"`
	// OutlineColor overrides the CSS color string for the text outline.
	OutlineColor *string `yaml:"outlineColor,omitempty"`
	// Shadow overrides the text drop shadow offset (x, y) in virtual points.
	Shadow *ScreenOffsetDoc `yaml:"shadow,omitempty"`
	// ShadowColor overrides the CSS color string for the text drop shadow.
	ShadowColor *string `yaml:"shadowColor,omitempty"`
	// ShadowBlur overrides the text drop shadow blur radius in virtual points.
	ShadowBlur *float32 `yaml:"shadowBlur,omitempty" schema:"minimum=0"`
	// Underline overrides whether the node's text is underlined.
	Underline *bool `yaml:"underline,omitempty"`
	// Strike overrides whether the node's text has a strikethrough.
	Strike *bool `yaml:"strike,omitempty"`
	// Wrap overrides the multi-line wrapping mode on label and button nodes: none, word, word_smart, or arbitrary.
	Wrap *string `yaml:"wrap,omitempty" schema:"enum=none|word|word_smart|arbitrary"`
	// Overrun overrides how text exceeding its width or maxLines is handled on label and button nodes: clip, ellipsis, or word_ellipsis.
	Overrun *string `yaml:"overrun,omitempty" schema:"enum=clip|ellipsis|word_ellipsis"`
	// MaxLines overrides the maximum number of visible lines on label and button nodes.
	MaxLines *int `yaml:"maxLines,omitempty" schema:"minimum=0"`
	// Background overrides the CSS background fill color.
	Background *string `yaml:"background,omitempty"`
	// CornerRadius overrides the corner radius in virtual points.
	CornerRadius *float32 `yaml:"cornerRadius,omitempty" schema:"minimum=0"`
	// Alpha overrides the node's initial opacity from 0 to 1.
	Alpha *float32 `yaml:"alpha,omitempty" schema:"minimum=0,maximum=1"`
	// ScaleX overrides the node's initial horizontal scale about Pivot.
	ScaleX *float32 `yaml:"scaleX,omitempty"`
	// ScaleY overrides the node's initial vertical scale about Pivot.
	ScaleY *float32 `yaml:"scaleY,omitempty"`
	// Rotation overrides the node's initial clockwise rotation in radians about Pivot.
	Rotation *float32 `yaml:"rotation,omitempty"`
	// Pivot overrides the normalized transform origin inside the node's bounds.
	Pivot *Pivot `yaml:"pivot,omitempty"`
	// Material overrides the node's GPU shader material on supported nodes.
	Material *ScreenMaterialDoc `yaml:"material,omitempty"`
	// Backdrop overrides the node's real-time backdrop blur and frosted-glass effect on supported nodes.
	Backdrop *ScreenBackdropDoc `yaml:"backdrop,omitempty"`
	// Scene overrides the project-relative *.scene.yaml path on viewport3d nodes.
	Scene *string `yaml:"scene,omitempty"`
	// Camera overrides the 3D camera, orbit, or minimap preset configuration on viewport3d nodes.
	Camera *ScreenCamera3DDoc `yaml:"camera,omitempty"`
	// RenderMode overrides the rendering mode on viewport3d nodes: auto, gpu, or software.
	RenderMode *string `yaml:"renderMode,omitempty" schema:"enum=auto|gpu|software"`
	// UpdateMode overrides the refresh cadence on viewport3d nodes: on_demand or always.
	UpdateMode *string `yaml:"updateMode,omitempty" schema:"enum=on_demand|always"`
	// RefreshRate overrides the maximum software refresh rate in Hz on viewport3d nodes (0 renders immediately when dirty).
	RefreshRate *float32 `yaml:"refreshRate,omitempty" schema:"minimum=0"`
	// Interaction overrides the pointer and gamepad camera interaction mode on viewport3d nodes: none, turntable, or orbit.
	Interaction *string `yaml:"interaction,omitempty" schema:"enum=none|turntable|orbit"`
	// TransparentBackground overrides whether a viewport3d clears to transparent alpha for compositing over UI frames.
	TransparentBackground *bool `yaml:"transparentBackground,omitempty"`
	// ClipContents overrides whether a container node clips overflowing child drawing and pointer hit-testing to its bounds.
	ClipContents *bool `yaml:"clipContents,omitempty"`
	// MSAA overrides the multi-sample antialiasing sample count on viewport3d nodes (0, 1, 2, or 4).
	MSAA *int `yaml:"msaa,omitempty" schema:"enum=0|1|2|4"`
}

// IsEmpty reports whether ov sets no override fields.
func (ov ScreenNodeOverride) IsEmpty() bool {
	return ov.SizeMode == nil &&
		ov.Width == nil &&
		ov.Height == nil &&
		ov.Padding == nil &&
		ov.Spacing == nil &&
		ov.TextKey == nil &&
		ov.PlaceholderKey == nil &&
		ov.Label == nil &&
		ov.TitleKey == nil &&
		ov.MessageKey == nil &&
		ov.FocusOrder == nil &&
		ov.TouchHitSize == nil &&
		ov.DeviceClasses == nil &&
		ov.Sprite == nil &&
		ov.SpriteFrame == nil &&
		ov.Scale == nil &&
		ov.SpriteCount == nil &&
		ov.Under == nil &&
		ov.Progress == nil &&
		ov.Over == nil &&
		ov.Min == nil &&
		ov.Max == nil &&
		ov.Step == nil &&
		ov.Value == nil &&
		ov.FillColor == nil &&
		ov.Style == nil &&
		ov.Variation == nil &&
		ov.Checked == nil &&
		ov.Group == nil &&
		ov.FontSize == nil &&
		ov.TextColor == nil &&
		ov.Outline == nil &&
		ov.OutlineColor == nil &&
		ov.Shadow == nil &&
		ov.ShadowColor == nil &&
		ov.ShadowBlur == nil &&
		ov.Underline == nil &&
		ov.Strike == nil &&
		ov.Wrap == nil &&
		ov.Overrun == nil &&
		ov.MaxLines == nil &&
		ov.Background == nil &&
		ov.CornerRadius == nil &&
		ov.Alpha == nil &&
		ov.ScaleX == nil &&
		ov.ScaleY == nil &&
		ov.Rotation == nil &&
		ov.Pivot == nil &&
		ov.Material == nil &&
		ov.Backdrop == nil &&
		ov.Scene == nil &&
		ov.Camera == nil &&
		ov.RenderMode == nil &&
		ov.UpdateMode == nil &&
		ov.RefreshRate == nil &&
		ov.Interaction == nil &&
		ov.TransparentBackground == nil &&
		ov.ClipContents == nil &&
		ov.MSAA == nil
}

// ScreenTabDoc defines one tab entry inside a tabs node in a *.screen.yaml document.
type ScreenTabDoc struct {
	// TextKey names a localized string in the project's l10n tables for the tab button label.
	TextKey string `yaml:"textKey" schema:"required,minLength=1"`
	// Child is the optional root widget node shown when this tab is selected.
	Child *ScreenNodeDoc `yaml:"child,omitempty"`
}

// ScreenNodeDoc is one node in a *.screen.yaml tree.
type ScreenNodeDoc struct {
	// ID uniquely identifies this node within the screen. Authored IDs must not contain "/"; ResolveScreen prefixes instanced node IDs with "<instanceID>/".
	ID string `yaml:"id" schema:"required,minLength=1"`
	// Type selects the widget or container kind. Required unless Screen names a reusable screen fragment (version 2).
	Type ScreenNodeType `yaml:"type,omitempty" schema:"enum=vbox|hbox|grid|flow|aspect_box|scroll|tabs|split_container|label|button|rich_label|sprite_row|color_rect|touch_stick|touch_button|container|image_progress|controller_reconnect|prompt|action_bar|text_field|image|progress_bar|slider|spin_box|color_button|toggle|list|custom|viewport3d"`
	// Kind names the game-registered custom widget builder in ScreenBuildOptions.Custom for custom nodes.
	Kind string `yaml:"kind,omitempty" schema:"minLength=1"`
	// Screen optionally names another *.screen.yaml file to instance at this node (slash-separated project-relative path, version 2). Instanced nodes receive IDs prefixed with "<id>/". Mutually exclusive with Type.
	Screen string `yaml:"screen,omitempty"`
	// Anchor positions the node relative to the screen or safe area: one of the nine anchor points or fill.
	Anchor ScreenAnchor `yaml:"anchor,omitempty" schema:"enum=top_left|top_center|top_right|center_left|center|center_right|bottom_left|bottom_center|bottom_right|fill"`
	// Offset shifts the node from its anchor in virtual points. For right and bottom anchors, positive values inset inward from that edge.
	Offset *ScreenOffsetDoc `yaml:"offset,omitempty"`
	// SafeArea keeps the node inside the display safe area (away from notches and home indicators). Nil defaults to true for non-fill anchors and false for fill.
	SafeArea *bool `yaml:"safeArea,omitempty"`
	// SizeMode selects whether width is fixed ("fixed", the default) or sizes to fit localized text ("fit_text") on label and button nodes.
	SizeMode SizeMode `yaml:"sizeMode,omitempty" schema:"enum=fixed|fit_text"`
	// Width is the node's fixed width in virtual points (0 uses intrinsic or container-determined width).
	Width float32 `yaml:"width,omitempty" schema:"minimum=0"`
	// Height is the node's fixed height in virtual points (0 uses intrinsic or container-determined height).
	Height float32 `yaml:"height,omitempty" schema:"minimum=0"`
	// Padding is the node's inner padding in virtual points (vbox, hbox, grid, flow, aspect_box, scroll, tabs, label, button, prompt, action_bar, text_field, list).
	Padding *ScreenPaddingDoc `yaml:"padding,omitempty"`
	// Spacing is the gap between children of a vbox, hbox, grid, flow, tabs, sprite_row, prompt, action_bar, or list node in virtual points.
	Spacing float32 `yaml:"spacing,omitempty" schema:"minimum=0"`
	// HSpacing overrides horizontal column spacing in virtual points on a grid node (0 uses Spacing).
	HSpacing float32 `yaml:"hSpacing,omitempty" schema:"minimum=0"`
	// VSpacing overrides vertical row spacing in virtual points on a grid node (0 uses Spacing).
	VSpacing float32 `yaml:"vSpacing,omitempty" schema:"minimum=0"`
	// LineSpacing is the cross-axis gap between wrapped lines in virtual points on a flow node.
	LineSpacing float32 `yaml:"lineSpacing,omitempty" schema:"minimum=0"`
	// Justify controls main-axis distribution of extra space on each wrapped line of a flow node: start (default), center, end, or space_between.
	Justify string `yaml:"justify,omitempty" schema:"enum=start|center|end|space_between"`
	// Ratio is the width/height aspect ratio preserved by an aspect_box node (defaults to 1 when omitted).
	Ratio float32 `yaml:"ratio,omitempty" schema:"exclusiveMinimum=0"`
	// Stretch selects how an aspect_box node fits its child: fit (default), cover, width_controls_height, or height_controls_width.
	Stretch string `yaml:"stretch,omitempty" schema:"enum=fit|cover|width_controls_height|height_controls_width"`
	// Vertical enables vertical scrolling on a scroll node (nil defaults to true unless horizontal is true).
	Vertical *bool `yaml:"vertical,omitempty"`
	// Horizontal enables horizontal scrolling on a scroll node.
	Horizontal bool `yaml:"horizontal,omitempty"`
	// Inertia enables drag and wheel coasting inertia on a scroll node (nil defaults to true).
	Inertia *bool `yaml:"inertia,omitempty"`
	// ScrollbarVisible controls scrollbar visibility on a scroll node: auto (default), always, or never.
	ScrollbarVisible string `yaml:"scrollbarVisible,omitempty" schema:"enum=auto|always|never"`
	// TabHeight sets the tab bar height in virtual points on a tabs node (0 defaults to 32).
	TabHeight float32 `yaml:"tabHeight,omitempty" schema:"minimum=0"`
	// TabSpacing sets the gap between tab buttons in virtual points on a tabs node (0 defaults to 6).
	TabSpacing float32 `yaml:"tabSpacing,omitempty" schema:"minimum=0"`
	// Selected sets the initial zero-based active tab index on a tabs node.
	Selected int `yaml:"selected,omitempty" schema:"minimum=0"`
	// TextKey names a localized string in the project's l10n tables (such as "hud.hint.lever") for label, button, touch_button, progress_bar, slider, and toggle nodes. Screen files store localization keys rather than literal text.
	TextKey string `yaml:"textKey,omitempty"`
	// Bind maps supported widget properties to registered game value paths.
	Bind map[string]string `yaml:"bind,omitempty"`
	// AccessibleName is the spoken name for this node. When empty, hosts may use the localized TextKey value.
	AccessibleName string `yaml:"a11yName,omitempty"`
	// AccessibleDescription is supplementary spoken help for this node.
	AccessibleDescription string `yaml:"a11yDescription,omitempty"`
	// AccessibleHidden omits decorative nodes from accessibility traversal.
	AccessibleHidden bool `yaml:"a11yHidden,omitempty"`
	// PlaceholderKey names a localized placeholder string in the project's l10n tables for text_field nodes.
	PlaceholderKey string `yaml:"placeholderKey,omitempty"`
	// MaxLength caps the number of runes a text_field accepts (0 means unlimited).
	MaxLength int `yaml:"maxLength,omitempty" schema:"minimum=0"`
	// Keyboard selects the keyboard hint for a text_field node: text (default), number, email, url, or ascii.
	Keyboard string `yaml:"keyboard,omitempty" schema:"enum=text|number|email|url|ascii"`
	// Secret masks entered characters on a text_field node (for passwords or codes).
	Secret bool `yaml:"secret,omitempty"`
	// OnSubmit names the callback ID in ScreenBuildOptions.OnSubmit invoked when a text_field is submitted.
	OnSubmit string `yaml:"onSubmit,omitempty" schema:"minLength=1"`
	// TitleKey names an optional localization string for the controller_reconnect title.
	TitleKey string `yaml:"titleKey,omitempty"`
	// MessageKey names an optional localization string for controller_reconnect recovery instructions.
	MessageKey string `yaml:"messageKey,omitempty"`
	// PromptAction selects an optional prompt-table action for the controller_reconnect glyph.
	PromptAction string `yaml:"promptAction,omitempty"`
	// Action names the input action displayed by a prompt node.
	Action string `yaml:"action,omitempty" schema:"minLength=1"`
	// Label names an optional localized caption displayed alongside a prompt.
	Label string `yaml:"label,omitempty" schema:"minLength=1"`
	// Actions lists the input actions displayed by an action_bar in authored order.
	Actions []string `yaml:"actions,omitempty" schema:"minItems=1"`
	// FocusOrder sets the explicit keyboard/gamepad focus traversal order (1-based; 0 means not explicitly ordered) on button, touch_button, text_field, slider, and toggle nodes.
	FocusOrder int `yaml:"focusOrder,omitempty" schema:"minimum=0"`
	// PointerFilter controls pointer propagation for this node: stop consumes a hit, pass reports it without consuming it, and ignore skips the node.
	PointerFilter string `yaml:"pointerFilter,omitempty" schema:"enum=stop|pass|ignore"`
	// TooltipKey names a localized tooltip string in the project's l10n tables shown after a hover, focus, or touch long-press delay.
	TooltipKey string `yaml:"tooltipKey,omitempty"`
	// TouchHitSize is the touch target diameter in virtual points for touch_stick, touch_button, or touch-interactive button, slider, and toggle nodes.
	TouchHitSize float32 `yaml:"touchHitSize,omitempty" schema:"minimum=0"`
	// DeviceClasses optionally restricts the node and its subtree to the listed device classes (for example [phone, tablet]). Empty shows on all devices; nested nodes must overlap their parent's allowed classes.
	DeviceClasses []DeviceClass `yaml:"deviceClasses,omitempty"`
	// Sprite is a project-relative path to a sprite image or atlas file (for example "art/ui/heart.png") for sprite_row and image nodes, followed by refs and game mv.
	Sprite string `yaml:"sprite,omitempty"`
	// SpriteFrame optionally names a frame inside a sprite atlas when Sprite points to an atlas JSON file on a sprite_row or image node.
	SpriteFrame string `yaml:"spriteFrame,omitempty"`
	// Scale selects how an image node draws its sprite: simple (default), nine_slice, tile, keep_aspect, keep_aspect_centered, or keep_aspect_covered.
	Scale ImageScale `yaml:"scale,omitempty" schema:"enum=simple|nine_slice|tile|keep_aspect|keep_aspect_centered|keep_aspect_covered"`
	// SpriteCount is the number of repeated icons in a sprite_row (defaults to 1 when Sprite is set).
	SpriteCount int `yaml:"spriteCount,omitempty" schema:"minimum=0"`
	// Direction selects the primary axis of a list node (vertical default, or horizontal) or flow node (horizontal default, or vertical).
	Direction string `yaml:"direction,omitempty" schema:"enum=vertical|horizontal"`
	// Columns is the number of items per cross-axis lane in a list or grid node (defaults to 1 when omitted).
	Columns int `yaml:"columns,omitempty" schema:"minimum=1"`
	// Item is the project-relative path to the *.screen.yaml fragment instantiated for each row of a list node (required on list nodes).
	Item string `yaml:"item,omitempty"`
	// ItemHeight is the height of each item in virtual points on a list node.
	ItemHeight float32 `yaml:"itemHeight,omitempty" schema:"exclusiveMinimum=0"`
	// ItemWidth is the width of each item in virtual points on a list node.
	ItemWidth float32 `yaml:"itemWidth,omitempty" schema:"exclusiveMinimum=0"`
	// Loop repeats items seamlessly around both ends on a list node (for carousels).
	Loop bool `yaml:"loop,omitempty"`
	// Under is a project-relative path to the image_progress background layer image, drawn in full first.
	Under string `yaml:"under,omitempty"`
	// Progress is a project-relative path to the image_progress fill layer image, revealed by the value along Fill.
	Progress string `yaml:"progress,omitempty"`
	// Over is a project-relative path to the image_progress foreground layer image, drawn in full last.
	Over string `yaml:"over,omitempty"`
	// Fill picks how an image_progress reveals its progress image: left_to_right (the default), right_to_left, top_to_bottom, bottom_to_top, center_h, center_v, clockwise, or counter_clockwise.
	Fill string `yaml:"fill,omitempty" schema:"enum=left_to_right|right_to_left|top_to_bottom|bottom_to_top|center_h|center_v|clockwise|counter_clockwise"`
	// StartAngle is the image_progress radial fill's starting angle in degrees (0 points right, positive is clockwise).
	StartAngle float32 `yaml:"startAngle,omitempty"`
	// Span is the image_progress radial fill's full sweep in degrees (0 defaults to 360).
	Span float32 `yaml:"span,omitempty" schema:"minimum=0,maximum=360"`
	// Min is the range's lower bound (defaults to 0) on image_progress, progress_bar, and slider nodes.
	Min float32 `yaml:"min,omitempty"`
	// Max is the range's upper bound (defaults to 1 when both min and max are 0) on image_progress, progress_bar, and slider nodes.
	Max float32 `yaml:"max,omitempty"`
	// Step is the keyboard and gamepad step increment on slider nodes (0 defaults to (max - min) / 10).
	Step float32 `yaml:"step,omitempty" schema:"minimum=0"`
	// Value is the initial value within [min, max] on image_progress, progress_bar, and slider nodes; game code updates it at runtime.
	Value float32 `yaml:"value,omitempty"`
	// FillColor is an optional CSS color string parsed with core.ParseColor for the filled portion of a progress_bar node.
	FillColor string `yaml:"fillColor,omitempty"`
	// Style picks the visual presentation of a toggle node: checkbox (default) or switch.
	Style string `yaml:"style,omitempty" schema:"enum=checkbox|switch"`
	// Variation names a variation in the screen's theme (such as danger_button, title or dialog_panel) that styles a widget or container node in place of its widget type's style. game check refuses a name the theme does not define or a variation of another widget type.
	Variation string `yaml:"variation,omitempty" schema:"minLength=1"`
	// Checked sets the initial checked state of a toggle node.
	Checked bool `yaml:"checked,omitempty"`
	// Group optionally assigns a toggle node to a named radio group where turning one toggle on turns others in the same group off.
	Group string `yaml:"group,omitempty" schema:"minLength=1"`
	// FontSize overrides the text font size in virtual points for text-bearing nodes (label, button, touch_button, progress_bar, slider, toggle, prompt, action_bar, text_field).
	FontSize float32 `yaml:"fontSize,omitempty" schema:"minimum=0"`
	// TextColor is an optional CSS color string parsed with core.ParseColor for text-bearing nodes or the thumbstick knob (touch_stick).
	TextColor string `yaml:"textColor,omitempty"`
	// Outline is the text outline width in virtual points for text-bearing nodes (label, button, touch_button, progress_bar, slider, toggle, prompt, action_bar, text_field).
	Outline float32 `yaml:"outline,omitempty" schema:"minimum=0"`
	// OutlineColor is an optional CSS color string parsed with core.ParseColor for the text outline.
	OutlineColor string `yaml:"outlineColor,omitempty"`
	// Shadow is an optional drop shadow offset (x, y) in virtual points for text-bearing nodes.
	Shadow *ScreenOffsetDoc `yaml:"shadow,omitempty"`
	// ShadowColor is an optional CSS color string parsed with core.ParseColor for the text drop shadow.
	ShadowColor string `yaml:"shadowColor,omitempty"`
	// ShadowBlur is an optional drop shadow blur radius in virtual points for platform text.
	ShadowBlur float32 `yaml:"shadowBlur,omitempty" schema:"minimum=0"`
	// Underline draws a line under the node's text when true.
	Underline bool `yaml:"underline,omitempty"`
	// Strike draws a line through the node's text when true.
	Strike bool `yaml:"strike,omitempty"`
	// Wrap controls multi-line wrapping on label and button nodes: none (default), word, word_smart, or arbitrary.
	Wrap string `yaml:"wrap,omitempty" schema:"enum=none|word|word_smart|arbitrary"`
	// Overrun controls how text exceeding its width or maxLines is handled on label and button nodes: clip, ellipsis, or word_ellipsis.
	Overrun string `yaml:"overrun,omitempty" schema:"enum=clip|ellipsis|word_ellipsis"`
	// MaxLines caps the number of visible lines on label and button nodes (0 means unlimited when wrapping, or single line when not wrapping).
	MaxLines int `yaml:"maxLines,omitempty" schema:"minimum=0"`
	// Background is an optional CSS color string parsed with core.ParseColor for canvas nodes other than image_progress. It sets the track color on progress_bar, tints fallback sprite_row icons and the touch_stick ring, and fills other nodes.
	Background string `yaml:"background,omitempty"`
	// CornerRadius is an optional corner radius in virtual points (vbox, hbox, container, label, button, color_rect, prompt, action_bar).
	CornerRadius float32 `yaml:"cornerRadius,omitempty" schema:"minimum=0"`
	// Alpha sets the node's initial opacity from 0 to 1 (nil defaults to 1).
	Alpha *float32 `yaml:"alpha,omitempty" schema:"minimum=0,maximum=1"`
	// ScaleX sets the node's initial horizontal scale about Pivot (nil defaults to 1; negative mirrors).
	ScaleX *float32 `yaml:"scaleX,omitempty"`
	// ScaleY sets the node's initial vertical scale about Pivot (nil defaults to 1; negative mirrors).
	ScaleY *float32 `yaml:"scaleY,omitempty"`
	// Rotation sets the node's initial clockwise rotation in radians about Pivot.
	Rotation float32 `yaml:"rotation,omitempty"`
	// Pivot sets the normalized origin inside the node's bounds for scale and rotation (nil defaults to center 0.5, 0.5).
	Pivot *Pivot `yaml:"pivot,omitempty"`
	// Material optionally binds a GPU shader preset or custom shader to this node (container, vbox, hbox, button, progress_bar, image_progress, image, color_rect).
	Material *ScreenMaterialDoc `yaml:"material,omitempty"`
	// Backdrop optionally configures real-time backdrop blur and frosted-glass rendering behind this node (container, vbox, hbox, grid, flow, aspect_box, scroll, tabs, button, color_rect).
	Backdrop *ScreenBackdropDoc `yaml:"backdrop,omitempty"`
	// Scene optionally names a project-relative *.scene.yaml file rendered by a viewport3d node.
	Scene string `yaml:"scene,omitempty"`
	// Camera optionally configures the 3D camera, orbit controls, or orthographic top-down minimap preset of a viewport3d node.
	Camera *ScreenCamera3DDoc `yaml:"camera,omitempty"`
	// RenderMode selects how a viewport3d node renders: auto (default), gpu, or software.
	RenderMode string `yaml:"renderMode,omitempty" schema:"enum=auto|gpu|software"`
	// UpdateMode selects how often a viewport3d node re-renders: on_demand (default) or always.
	UpdateMode string `yaml:"updateMode,omitempty" schema:"enum=on_demand|always"`
	// RefreshRate caps software re-renders of a viewport3d node in Hz (0 renders immediately when dirty).
	RefreshRate float32 `yaml:"refreshRate,omitempty" schema:"minimum=0"`
	// Interaction selects built-in pointer and gamepad camera controls on a viewport3d node: none (default), turntable, or orbit.
	Interaction string `yaml:"interaction,omitempty" schema:"enum=none|turntable|orbit"`
	// TransparentBackground clears a viewport3d node to transparent alpha so 3D geometry composites over UI panels and frames.
	TransparentBackground bool `yaml:"transparentBackground,omitempty"`
	// MSAA sets the multi-sample antialiasing sample count on a viewport3d node (0 or 1 for off, 2 or 4 for MSAA).
	MSAA int `yaml:"msaa,omitempty" schema:"enum=0|1|2|4"`
	// ClipContents clips overflowing child drawing and pointer hit-testing to container bounds on vbox, hbox, grid, flow, container, and split_container nodes.
	ClipContents bool `yaml:"clipContents,omitempty"`
	// SplitRatio sets the initial First pane fraction in [0, 1] on a split_container node (0 defaults to 0.5).
	SplitRatio float32 `yaml:"splitRatio,omitempty" schema:"minimum=0,maximum=1"`
	// MinFirst sets the minimum First pane size in virtual points on a split_container node.
	MinFirst float32 `yaml:"minFirst,omitempty" schema:"minimum=0"`
	// MinSecond sets the minimum Second pane size in virtual points on a split_container node.
	MinSecond float32 `yaml:"minSecond,omitempty" schema:"minimum=0"`
	// GrabberWidth sets the divider thickness in virtual points on a split_container node (0 defaults to 8).
	GrabberWidth float32 `yaml:"grabberWidth,omitempty" schema:"minimum=0"`
	// Draggable enables pointer and keyboard divider dragging on a split_container node (nil defaults to true).
	Draggable *bool `yaml:"draggable,omitempty"`
	// Collapsed collapses a split_container node to its primary visible pane and hides the divider.
	Collapsed bool `yaml:"collapsed,omitempty"`
	// Precision sets the decimal digit count formatted on a spin_box node (0 to 8).
	Precision int `yaml:"precision,omitempty" schema:"minimum=0,maximum=8"`
	// Prefix sets an optional string displayed before the number on a spin_box node.
	Prefix string `yaml:"prefix,omitempty"`
	// Suffix sets an optional string displayed after the number on a spin_box node.
	Suffix string `yaml:"suffix,omitempty"`
	// Editable enables direct keyboard text entry on a spin_box node (nil defaults to true).
	Editable *bool `yaml:"editable,omitempty"`
	// ShowAlpha enables alpha selection and display on a color_button node.
	ShowAlpha bool `yaml:"showAlpha,omitempty"`
	// ShowHex displays the hex color code on a color_button node when textKey is omitted.
	ShowHex bool `yaml:"showHex,omitempty"`
	// Overrides customizes nodes inside an instanced Screen fragment by their IDs in that fragment (such as "label" or nested "badge/count"). Requires Screen (version 2).
	Overrides map[string]ScreenNodeOverride `yaml:"overrides,omitempty"`
	// States declares named state sets on this node, each overriding fields of nodes in this node's subtree by ID.
	States map[string]ScreenStateSetDoc `yaml:"states,omitempty"`
	// Child is the single child node for aspect_box and scroll nodes.
	Child *ScreenNodeDoc `yaml:"child,omitempty"`
	// Tabs defines the tab pages for a tabs node.
	Tabs []ScreenTabDoc `yaml:"tabs,omitempty" schema:"minItems=1"`
	// Children are nested child nodes for container types (vbox, hbox, grid, flow, container) or extra children appended to an instanced screen fragment.
	Children []ScreenNodeDoc `yaml:"children,omitempty"`
}

// KeepInSafeArea reports whether the node stays inside the display safe area.
// When SafeArea is nil, non-fill anchors default to true and AnchorFill defaults to false.
func (n *ScreenNodeDoc) KeepInSafeArea() bool {
	if n == nil {
		return true
	}
	if n.SafeArea != nil {
		return *n.SafeArea
	}
	return n.Anchor != AnchorFill
}

// EffectiveAnchor returns n.Anchor, defaulting to AnchorTopLeft when empty.
func (n *ScreenNodeDoc) EffectiveAnchor() ScreenAnchor {
	if n == nil || n.Anchor == "" {
		return AnchorTopLeft
	}
	return n.Anchor
}

// EffectiveScaleMode maps doc.ScaleMode to a gameui.ScaleMode, defaulting to ScaleFit.
func (doc *ScreenDoc) EffectiveScaleMode() ScaleMode {
	if doc == nil {
		return ScaleFit
	}
	switch doc.ScaleMode {
	case ScreenScaleFill:
		return ScaleFill
	case ScreenScaleStretch:
		return ScaleStretch
	case ScreenScaleInteger:
		return ScaleInteger
	case ScreenScaleExpand:
		return ScaleExpand
	default:
		return ScaleFit
	}
}

// EffectiveOrientation returns doc.Orientation, defaulting to ScreenOrientationAny when empty.
func (doc *ScreenDoc) EffectiveOrientation() ScreenOrientation {
	if doc == nil || doc.Orientation == "" {
		return ScreenOrientationAny
	}
	return doc.Orientation
}

const (
	maxScreenNodeDepth = 64
	fixScreenDoc       = "write the screen file as version: 1 or version: 2 with positive designWidth and designHeight and valid UI nodes"
	fixScreenVersion   = "set version: 1 or version: 2 at the top of the screen file"
	fixScreenV2        = "set version: 2 at the top of the screen file to use screen fragment instances and overrides"
	fixScreenYAMLRef   = "expand the value inline; screen files do not allow YAML anchors, aliases, or merge keys"
)

// ParseScreen decodes and validates a versioned *.screen.yaml document.
// Unknown fields, fields unsupported by a node's type, disjoint nested deviceClasses, trailing YAML documents,
// YAML anchors/aliases/merge keys, missing or unsupported versions, duplicate node IDs, duplicate focus orders,
// invalid enums or colors, and non-finite numbers are refused.
//
// Errors are *loaderr.Error values carrying line, column, field path, and fix guidance; callers that read from a file
// can attach the file path with loaderr.WithFile.
func ParseScreen(data []byte) (*ScreenDoc, error) {
	doc, err := parseScreenDoc(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixScreenDoc)
	}
	return doc, nil
}

// LoadScreenFS reads and parses a *.screen.yaml file from fsys, attaching name to any returned error.
func LoadScreenFS(fsys fs.FS, name string) (*ScreenDoc, error) {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, fmt.Errorf("gameui: read screen %s: %w", name, err)
	}
	doc, err := ParseScreen(data)
	if err != nil {
		return nil, loaderr.WithFile(err, name)
	}
	return doc, nil
}

func parseScreenDoc(data []byte) (*ScreenDoc, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("gameui: empty screen document")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	var doc ScreenDoc
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("gameui: empty screen document")
		}
		return nil, fmt.Errorf("gameui: decode screen: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, errors.New("gameui: unexpected trailing YAML document in screen file")
		}
		return nil, fmt.Errorf("gameui: decode screen: %w", err)
	}
	if err := ValidateScreen(&doc); err != nil {
		return nil, err
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("gameui: decode screen: %w", err)
	}
	if err := checkPlainScreenNode(&root, doc.Version); err != nil {
		return nil, err
	}
	return &doc, nil
}

func checkPlainScreenNode(n *yaml.Node, version int) error {
	if err := checkNoScreenYAMLRefs(n); err != nil {
		return err
	}
	doc := n
	if doc.Kind == yaml.DocumentNode && len(doc.Content) == 1 {
		doc = doc.Content[0]
	}
	if doc.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(doc.Content); i += 2 {
		key := doc.Content[i].Value
		val := doc.Content[i+1]
		if key == "version" {
			if want := strconv.Itoa(version); val.Value != want {
				return loaderr.Errorf("version", "write the version as "+want, "gameui: screen version %q must be written as %s", val.Value, want)
			}
		}
		if key == "nodes" && val.Kind == yaml.SequenceNode {
			if version < 2 {
				if err := checkNoV2ScreenKeys(val, []any{"nodes"}); err != nil {
					return err
				}
			}
			if err := checkScreenYAMLNodes(val, []any{"nodes"}); err != nil {
				return err
			}
			if err := checkScreenYAMLPositiveNodeFields(val, []any{"nodes"}); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkNoV2ScreenKeys(seq *yaml.Node, path []any) error {
	if seq == nil || seq.Kind != yaml.SequenceNode {
		return nil
	}
	for i, item := range seq.Content {
		nodePath := make([]any, 0, len(path)+1)
		nodePath = append(nodePath, path...)
		nodePath = append(nodePath, i)
		if err := checkNoV2ScreenNode(item, nodePath); err != nil {
			return err
		}
	}
	return nil
}

func checkNoV2ScreenNode(item *yaml.Node, nodePath []any) error {
	if item == nil || item.Kind != yaml.MappingNode {
		return nil
	}
	var children, child, tabs *yaml.Node
	for j := 0; j+1 < len(item.Content); j += 2 {
		k := item.Content[j]
		v := item.Content[j+1]
		switch k.Value {
		case "screen", "overrides":
			fp := make([]any, 0, len(nodePath)+1)
			fp = append(fp, nodePath...)
			fp = append(fp, k.Value)
			return &loaderr.Error{
				Line:    k.Line,
				Column:  k.Column,
				Field:   loaderr.Path(fp...),
				Problem: fmt.Sprintf("gameui: %s requires screen version 2", k.Value),
				Fix:     fixScreenV2,
			}
		case "children":
			children = v
		case "child":
			child = v
		case "tabs":
			tabs = v
		}
	}
	if children != nil {
		if err := checkNoV2ScreenKeys(children, append(slices.Clone(nodePath), "children")); err != nil {
			return err
		}
	}
	if child != nil {
		if err := checkNoV2ScreenNode(child, append(slices.Clone(nodePath), "child")); err != nil {
			return err
		}
	}
	if tabs != nil && tabs.Kind == yaml.SequenceNode {
		for ti, tabItem := range tabs.Content {
			if tabItem.Kind != yaml.MappingNode {
				continue
			}
			for tj := 0; tj+1 < len(tabItem.Content); tj += 2 {
				if tabItem.Content[tj].Value == "child" {
					tabChildPath := append(slices.Clone(nodePath), "tabs", ti, "child")
					if err := checkNoV2ScreenNode(tabItem.Content[tj+1], tabChildPath); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

func checkScreenYAMLNodes(seq *yaml.Node, path []any) error {
	for i, item := range seq.Content {
		nodePath := make([]any, 0, len(path)+1)
		nodePath = append(nodePath, path...)
		nodePath = append(nodePath, i)
		if err := checkScreenYAMLNode(item, nodePath); err != nil {
			return err
		}
	}
	return nil
}

func checkScreenYAMLNode(item *yaml.Node, nodePath []any) error {
	if item == nil || item.Kind != yaml.MappingNode {
		return nil
	}
	var id string
	var nt ScreenNodeType
	var hasScreen bool
	for j := 0; j+1 < len(item.Content); j += 2 {
		switch item.Content[j].Value {
		case "id":
			id = item.Content[j+1].Value
		case "type":
			nt = ScreenNodeType(item.Content[j+1].Value)
		case "screen":
			if item.Content[j+1].Value != "" {
				hasScreen = true
			}
		}
	}
	effType := nt
	if effType == "" && hasScreen {
		effType = NodeContainer
	}
	var minKey, maxKey *yaml.Node
	var minVal, maxVal float64
	var hasMin, hasMax bool
	for j := 0; j+1 < len(item.Content); j += 2 {
		k := item.Content[j]
		v := item.Content[j+1]
		fp := loaderr.Path(append(slices.Clone(nodePath), k.Value)...)
		switch k.Value {
		case "min":
			if !nodeSupportsRange(effType) {
				return &loaderr.Error{Line: k.Line, Column: k.Column, Field: fp, Problem: fmt.Sprintf("gameui: node %q of type %q does not support min", id, effType), Fix: "remove min; only image_progress, progress_bar, slider, and spin_box nodes support min"}
			}
			var parsed float64
			if v.Decode(&parsed) == nil && !math.IsNaN(parsed) {
				minKey, minVal, hasMin = k, parsed, true
			}
		case "max":
			if !nodeSupportsRange(effType) {
				return &loaderr.Error{Line: k.Line, Column: k.Column, Field: fp, Problem: fmt.Sprintf("gameui: node %q of type %q does not support max", id, effType), Fix: "remove max; only image_progress, progress_bar, slider, and spin_box nodes support max"}
			}
			var parsed float64
			if v.Decode(&parsed) == nil && !math.IsNaN(parsed) {
				maxKey, maxVal, hasMax = k, parsed, true
			}
		case "value":
			if !nodeSupportsRange(effType) {
				return &loaderr.Error{Line: k.Line, Column: k.Column, Field: fp, Problem: fmt.Sprintf("gameui: node %q of type %q does not support value", id, effType), Fix: "remove value; only image_progress, progress_bar, slider, and spin_box nodes support value"}
			}
		case "step":
			if effType != NodeSlider && effType != NodeSpinBox {
				return &loaderr.Error{Line: k.Line, Column: k.Column, Field: fp, Problem: fmt.Sprintf("gameui: node %q of type %q does not support step", id, effType), Fix: "remove step; only slider and spin_box nodes support step"}
			}
		case "fillColor":
			if effType != NodeProgressBar {
				return &loaderr.Error{Line: k.Line, Column: k.Column, Field: fp, Problem: fmt.Sprintf("gameui: node %q of type %q does not support fillColor", id, effType), Fix: "remove fillColor; only progress_bar nodes support fillColor"}
			}
		case "style":
			if effType != NodeToggle {
				return &loaderr.Error{Line: k.Line, Column: k.Column, Field: fp, Problem: fmt.Sprintf("gameui: node %q of type %q does not support style", id, effType), Fix: "remove style; only toggle nodes support style"}
			}
		case "checked":
			if effType != NodeToggle {
				return &loaderr.Error{Line: k.Line, Column: k.Column, Field: fp, Problem: fmt.Sprintf("gameui: node %q of type %q does not support checked", id, effType), Fix: "remove checked; only toggle nodes support checked"}
			}
		case "group":
			if effType != NodeToggle {
				return &loaderr.Error{Line: k.Line, Column: k.Column, Field: fp, Problem: fmt.Sprintf("gameui: node %q of type %q does not support group", id, effType), Fix: "remove group; only toggle nodes support group"}
			}
		case "clipContents":
			if !nodeSupportsClipContents(effType) {
				return &loaderr.Error{Line: k.Line, Column: k.Column, Field: fp, Problem: fmt.Sprintf("gameui: node %q of type %q does not support clipContents", id, effType), Fix: "remove clipContents; only vbox, hbox, grid, flow, container, and split_container nodes support clipContents"}
			}
		case "splitRatio", "minFirst", "minSecond", "grabberWidth", "draggable", "collapsed":
			if effType != NodeSplitContainer {
				return &loaderr.Error{Line: k.Line, Column: k.Column, Field: fp, Problem: fmt.Sprintf("gameui: node %q of type %q does not support %s", id, effType, k.Value), Fix: fmt.Sprintf("remove %s; only split_container nodes support %s", k.Value, k.Value)}
			}
		case "precision", "prefix", "suffix", "editable":
			if effType != NodeSpinBox {
				return &loaderr.Error{Line: k.Line, Column: k.Column, Field: fp, Problem: fmt.Sprintf("gameui: node %q of type %q does not support %s", id, effType, k.Value), Fix: fmt.Sprintf("remove %s; only spin_box nodes support %s", k.Value, k.Value)}
			}
		case "showAlpha", "showHex":
			if effType != NodeColorButton {
				return &loaderr.Error{Line: k.Line, Column: k.Column, Field: fp, Problem: fmt.Sprintf("gameui: node %q of type %q does not support %s", id, effType, k.Value), Fix: fmt.Sprintf("remove %s; only color_button nodes support %s", k.Value, k.Value)}
			}
		case "children":
			if v.Kind == yaml.SequenceNode {
				childPath := append(slices.Clone(nodePath), "children")
				if err := checkScreenYAMLNodes(v, childPath); err != nil {
					return err
				}
			}
		case "child":
			if v.Kind == yaml.MappingNode {
				if err := checkScreenYAMLNode(v, append(slices.Clone(nodePath), "child")); err != nil {
					return err
				}
			}
		case "tabs":
			if v.Kind == yaml.SequenceNode {
				for ti, tabItem := range v.Content {
					if tabItem.Kind != yaml.MappingNode {
						continue
					}
					for tj := 0; tj+1 < len(tabItem.Content); tj += 2 {
						if tabItem.Content[tj].Value == "child" {
							if err := checkScreenYAMLNode(tabItem.Content[tj+1], append(slices.Clone(nodePath), "tabs", ti, "child")); err != nil {
								return err
							}
						}
					}
				}
			}
		}
	}
	if hasMin && hasMax && minVal >= maxVal {
		targetKey := maxKey
		targetField := "max"
		if targetKey == nil {
			targetKey = minKey
			targetField = "min"
		}
		fp := loaderr.Path(append(slices.Clone(nodePath), targetField)...)
		return &loaderr.Error{
			Line:    targetKey.Line,
			Column:  targetKey.Column,
			Field:   fp,
			Problem: fmt.Sprintf("gameui: node %q range [%v, %v] requires min < max", id, minVal, maxVal),
			Fix:     "set max greater than min (or omit both for the default [0, 1] range)",
		}
	}
	return nil
}

func checkScreenYAMLPositiveNodeFields(seq *yaml.Node, path []any) error {
	if seq == nil || seq.Kind != yaml.SequenceNode {
		return nil
	}
	for i, item := range seq.Content {
		nodePath := make([]any, 0, len(path)+1)
		nodePath = append(nodePath, path...)
		nodePath = append(nodePath, i)
		if err := checkScreenYAMLPositiveSingleNode(item, nodePath); err != nil {
			return err
		}
	}
	return nil
}

func checkScreenYAMLPositiveSingleNode(item *yaml.Node, nodePath []any) error {
	if item == nil || item.Kind != yaml.MappingNode {
		return nil
	}
	var children, child, tabs *yaml.Node
	for j := 0; j+1 < len(item.Content); j += 2 {
		k := item.Content[j]
		v := item.Content[j+1]
		switch k.Value {
		case "columns":
			if iv, err := strconv.Atoi(v.Value); err == nil && iv <= 0 {
				fp := append(slices.Clone(nodePath), "columns")
				return &loaderr.Error{
					Line:    v.Line,
					Column:  v.Column,
					Field:   loaderr.Path(fp...),
					Problem: fmt.Sprintf("gameui: columns must be at least 1, got %d", iv),
					Fix:     "set columns to a positive integer (1 or greater), or omit it",
				}
			}
		case "itemHeight", "itemWidth":
			if fv, err := strconv.ParseFloat(v.Value, 32); err == nil && fv <= 0 {
				fp := append(slices.Clone(nodePath), k.Value)
				return &loaderr.Error{
					Line:    v.Line,
					Column:  v.Column,
					Field:   loaderr.Path(fp...),
					Problem: fmt.Sprintf("gameui: list %s must be positive, got %s", k.Value, v.Value),
					Fix:     fmt.Sprintf("set %s to a positive number in virtual points, or omit it", k.Value),
				}
			}
		case "ratio":
			if fv, err := strconv.ParseFloat(v.Value, 32); err == nil && fv <= 0 {
				fp := append(slices.Clone(nodePath), "ratio")
				return &loaderr.Error{
					Line:    v.Line,
					Column:  v.Column,
					Field:   loaderr.Path(fp...),
					Problem: fmt.Sprintf("gameui: aspect_box ratio must be positive, got %s", v.Value),
					Fix:     "set ratio to a positive width/height ratio (such as 1.777 or 0.716), or omit it",
				}
			}
		case "camera":
			if err := checkScreenYAMLPositiveCamera3D(v, append(slices.Clone(nodePath), "camera")); err != nil {
				return err
			}
		case "overrides":
			if v.Kind == yaml.MappingNode {
				for oi := 0; oi+1 < len(v.Content); oi += 2 {
					ovKey := v.Content[oi].Value
					ovNode := v.Content[oi+1]
					if ovNode.Kind != yaml.MappingNode {
						continue
					}
					for oj := 0; oj+1 < len(ovNode.Content); oj += 2 {
						if ovNode.Content[oj].Value == "camera" {
							if err := checkScreenYAMLPositiveCamera3D(ovNode.Content[oj+1], append(slices.Clone(nodePath), "overrides", ovKey, "camera")); err != nil {
								return err
							}
						}
					}
				}
			}
		case "children":
			children = v
		case "child":
			child = v
		case "tabs":
			tabs = v
		}
	}
	if children != nil {
		if err := checkScreenYAMLPositiveNodeFields(children, append(slices.Clone(nodePath), "children")); err != nil {
			return err
		}
	}
	if child != nil {
		if err := checkScreenYAMLPositiveSingleNode(child, append(slices.Clone(nodePath), "child")); err != nil {
			return err
		}
	}
	if tabs != nil && tabs.Kind == yaml.SequenceNode {
		for ti, tabItem := range tabs.Content {
			if tabItem.Kind != yaml.MappingNode {
				continue
			}
			for tj := 0; tj+1 < len(tabItem.Content); tj += 2 {
				if tabItem.Content[tj].Value == "child" {
					if err := checkScreenYAMLPositiveSingleNode(tabItem.Content[tj+1], append(slices.Clone(nodePath), "tabs", ti, "child")); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

func checkNoScreenYAMLRefs(n *yaml.Node) error {
	if n.Kind == yaml.AliasNode {
		return &loaderr.Error{Line: n.Line, Column: n.Column, Problem: fmt.Sprintf("gameui: screen line %d: YAML aliases are not allowed", n.Line), Fix: fixScreenYAMLRef}
	}
	if n.Anchor != "" {
		return &loaderr.Error{Line: n.Line, Column: n.Column, Problem: fmt.Sprintf("gameui: screen line %d: YAML anchors are not allowed", n.Line), Fix: fixScreenYAMLRef}
	}
	for i, c := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 0 && c.Tag == "!!merge" {
			return &loaderr.Error{Line: c.Line, Column: c.Column, Problem: fmt.Sprintf("gameui: screen line %d: YAML merge keys are not allowed", c.Line), Fix: fixScreenYAMLRef}
		}
		if err := checkNoScreenYAMLRefs(c); err != nil {
			return err
		}
	}
	return nil
}

// ValidateScreen validates doc against its *.screen.yaml schema version (1 or 2) and invariants.
// Authored documents refuse "/" in node IDs; self-contained documents returned by ResolveScreen allow "/"-prefixed instanced IDs.
func ValidateScreen(doc *ScreenDoc) error {
	if doc == nil {
		return errors.New("gameui: nil screen document")
	}
	return validateScreen(doc, doc.resolved)
}

func validateScreen(doc *ScreenDoc, allowResolvedIDs bool) error {
	if doc == nil {
		return errors.New("gameui: nil screen document")
	}
	switch {
	case doc.Version >= ScreenMinVersion && doc.Version <= ScreenFormatVersion:
	case doc.Version == 0:
		return loaderr.Errorf("version", fixScreenVersion, "gameui: screen is missing version (want %d..%d)", ScreenMinVersion, ScreenFormatVersion)
	default:
		return loaderr.Errorf("version", fixScreenVersion, "gameui: unsupported screen version %d (want %d..%d)", doc.Version, ScreenMinVersion, ScreenFormatVersion)
	}
	if doc.UID != "" && !validScreenUID(doc.UID) {
		return loaderr.Errorf("uid", "remove the uid or generate one with game index", "gameui: invalid screen uid %q", doc.UID)
	}
	if !isPositiveFinite32(doc.DesignWidth) {
		return loaderr.Errorf("designWidth", "set designWidth to a positive number such as 640", "gameui: designWidth must be positive, got %v", doc.DesignWidth)
	}
	if !isPositiveFinite32(doc.DesignHeight) {
		return loaderr.Errorf("designHeight", "set designHeight to a positive number such as 360", "gameui: designHeight must be positive, got %v", doc.DesignHeight)
	}
	if doc.ScaleMode != "" && !isValidScaleMode(doc.ScaleMode) {
		return loaderr.Errorf("scaleMode", "use one of fit, fill, stretch, integer, or expand", "gameui: unknown scaleMode %q", doc.ScaleMode)
	}
	if doc.Orientation != "" && !isValidOrientation(doc.Orientation) {
		return loaderr.Errorf("orientation", "use one of any, landscape, or portrait", "gameui: unknown orientation %q", doc.Orientation)
	}
	if doc.Theme != "" && !validScreenAssetPath(doc.Theme) {
		return loaderr.Errorf("theme", "set theme to a slash-separated project-relative path such as themes/forest.theme.yaml", "gameui: screen has invalid theme path %q", doc.Theme)
	}
	for _, name := range slices.Sorted(maps.Keys(doc.Animations)) {
		if name == "" || strings.TrimSpace(name) != name || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return loaderr.Errorf("animations", "give each screen animation a non-empty name without surrounding spaces or control characters", "gameui: invalid screen animation name %q", name)
		}
		animPath := doc.Animations[name]
		if !validScreenAssetPath(animPath) {
			return loaderr.Errorf(loaderr.Path("animations", name), "set the animation path to a slash-separated project-relative path such as anims/reward_in.animation.yaml", "gameui: screen animation %q has invalid path %q", name, animPath)
		}
	}

	seenIDs := make(map[string]bool)
	allNodes := make(map[string]*ScreenNodeDoc)
	seenFocus := make(map[int]string)
	seenGroupChecked := make(map[string]string)
	seenReconnect := false
	for i := range doc.Nodes {
		node := &doc.Nodes[i]
		if err := validateScreenNode(doc.Version, allowResolvedIDs, node, []any{"nodes", i}, 0, deviceClassFilter{}, seenIDs, allNodes, seenFocus, seenGroupChecked); err != nil {
			return err
		}
		if node.Type == NodeControllerReconnect {
			if seenReconnect {
				return loaderr.Errorf(loaderr.Path("nodes", i, "type"), "keep one controller_reconnect overlay per screen", "gameui: node %q is a second controller_reconnect overlay", node.ID)
			}
			seenReconnect = true
		}
	}
	if err := validateScreenStates(doc, allNodes); err != nil {
		return err
	}
	return nil
}

func validAuthoredNodeID(id string) bool {
	return id != "" && strings.TrimSpace(id) == id && strings.IndexFunc(id, unicode.IsControl) < 0 && !strings.ContainsRune(id, '/')
}

func validSlashNodeID(id string) bool {
	if id == "" || strings.TrimSpace(id) != id || strings.IndexFunc(id, unicode.IsControl) >= 0 {
		return false
	}
	for seg := range strings.SplitSeq(id, "/") {
		if !validAuthoredNodeID(seg) {
			return false
		}
	}
	return true
}

func validateScreenNode(version int, allowResolvedIDs bool, n *ScreenNodeDoc, path []any, depth int, parentClasses deviceClassFilter, seenIDs map[string]bool, allNodes map[string]*ScreenNodeDoc, seenFocus map[int]string, seenGroupChecked map[string]string) error {
	if depth > maxScreenNodeDepth {
		return loaderr.Errorf(loaderr.Path(path...), "flatten the node hierarchy to stay within the maximum nesting depth", "gameui: node nesting exceeds maximum depth %d", maxScreenNodeDepth)
	}
	fieldPath := func(sub ...any) string {
		all := make([]any, 0, len(path)+len(sub))
		all = append(all, path...)
		all = append(all, sub...)
		return loaderr.Path(all...)
	}

	if allowResolvedIDs {
		if !validSlashNodeID(n.ID) {
			return loaderr.Errorf(fieldPath("id"), "give each node a non-empty id without surrounding spaces, empty slash segments, or control characters", "gameui: invalid node id %q", n.ID)
		}
	} else {
		if strings.ContainsRune(n.ID, '/') {
			return loaderr.Errorf(fieldPath("id"), "remove '/' from node id; '/' is reserved for instanced screen fragment node IDs", "gameui: node id %q cannot contain '/'", n.ID)
		}
		if !validAuthoredNodeID(n.ID) {
			return loaderr.Errorf(fieldPath("id"), "give each node a non-empty id without surrounding spaces or control characters", "gameui: invalid node id %q", n.ID)
		}
	}
	if seenIDs[n.ID] {
		return loaderr.Errorf(fieldPath("id"), "give each node in the screen a unique id", "gameui: duplicate node id %q", n.ID)
	}
	seenIDs[n.ID] = true
	allNodes[n.ID] = n

	if version < 2 {
		if n.Screen != "" {
			return loaderr.Errorf(fieldPath("screen"), fixScreenV2, "gameui: node %q: screen requires version 2, not %d", n.ID, version)
		}
		if len(n.Overrides) > 0 {
			return loaderr.Errorf(fieldPath("overrides"), fixScreenV2, "gameui: node %q: overrides requires version 2, not %d", n.ID, version)
		}
	}

	var effType ScreenNodeType
	if n.Screen != "" {
		if n.Type != "" {
			return loaderr.Errorf(fieldPath("type"), "remove type or screen; a screen fragment instance node sets screen instead of type", "gameui: node %q cannot set both type %q and screen %q", n.ID, n.Type, n.Screen)
		}
		if !validScreenAssetPath(n.Screen) {
			return loaderr.Errorf(fieldPath("screen"), "set screen to a slash-separated project-relative path such as screens/parts/big_button.screen.yaml", "gameui: node %q has invalid screen path %q", n.ID, n.Screen)
		}
		if err := validateScreenOverrides(n.ID, n.Overrides, path); err != nil {
			return err
		}
		effType = NodeContainer
	} else {
		if len(n.Overrides) > 0 {
			return loaderr.Errorf(fieldPath("overrides"), "set screen to the fragment file to override, or remove overrides", "gameui: node %q sets overrides without screen", n.ID)
		}
		if !isValidNodeType(n.Type) {
			return loaderr.Errorf(fieldPath("type"), "use one of vbox, hbox, grid, flow, aspect_box, scroll, tabs, label, button, rich_label, sprite_row, color_rect, touch_stick, touch_button, container, image_progress, controller_reconnect, prompt, action_bar, text_field, image, progress_bar, slider, toggle, list, custom, or viewport3d", "gameui: node %q has unknown type %q", n.ID, n.Type)
		}
		effType = n.Type
	}

	effClasses, err := validateScreenNodeFields(n, effType, fieldPath, depth, parentClasses, seenFocus, seenGroupChecked)
	if err != nil {
		return err
	}
	if len(n.Children) > 0 && !effType.IsContainer() {
		return loaderr.Errorf(fieldPath("children"), "only vbox, hbox, grid, flow, and container nodes may have children", "gameui: node %q of type %q cannot have children", n.ID, effType)
	}
	for i := range n.Children {
		childPath := make([]any, 0, len(path)+2)
		childPath = append(childPath, path...)
		childPath = append(childPath, "children", i)
		if err := validateScreenNode(version, allowResolvedIDs, &n.Children[i], childPath, depth+1, effClasses, seenIDs, allNodes, seenFocus, seenGroupChecked); err != nil {
			return err
		}
	}
	if n.Child != nil {
		if !nodeSupportsSingleChild(effType) {
			return loaderr.Errorf(fieldPath("child"), "only aspect_box and scroll nodes support child", "gameui: node %q of type %q cannot have child", n.ID, effType)
		}
		childPath := make([]any, 0, len(path)+1)
		childPath = append(childPath, path...)
		childPath = append(childPath, "child")
		if err := validateScreenNode(version, allowResolvedIDs, n.Child, childPath, depth+1, effClasses, seenIDs, allNodes, seenFocus, seenGroupChecked); err != nil {
			return err
		}
	}
	if effType == NodeTabs {
		for i := range n.Tabs {
			if n.Tabs[i].Child != nil {
				tabChildPath := make([]any, 0, len(path)+3)
				tabChildPath = append(tabChildPath, path...)
				tabChildPath = append(tabChildPath, "tabs", i, "child")
				if err := validateScreenNode(version, allowResolvedIDs, n.Tabs[i].Child, tabChildPath, depth+1, effClasses, seenIDs, allNodes, seenFocus, seenGroupChecked); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func validateScreenOverrides(nodeID string, overrides map[string]ScreenNodeOverride, nodePath []any) error {
	for _, targetID := range slices.Sorted(maps.Keys(overrides)) {
		ovPath := func(sub ...any) string {
			all := make([]any, 0, len(nodePath)+2+len(sub))
			all = append(all, nodePath...)
			all = append(all, "overrides", targetID)
			all = append(all, sub...)
			return loaderr.Path(all...)
		}
		if !validSlashNodeID(targetID) {
			return loaderr.Errorf(loaderr.Path(append(slices.Clone(nodePath), "overrides")...), "key each override by a valid node id inside the instanced fragment (for example label or badge/count)", "gameui: node %q has invalid override target id %q", nodeID, targetID)
		}
		ov := overrides[targetID]
		if ov.SizeMode != nil && *ov.SizeMode != SizeFixed && *ov.SizeMode != SizeFitText {
			return loaderr.Errorf(ovPath("sizeMode"), "use fixed or fit_text", "gameui: node %q override %q has unknown sizeMode %q", nodeID, targetID, *ov.SizeMode)
		}
		if ov.Width != nil && !isNonNegFinite32(*ov.Width) {
			return loaderr.Errorf(ovPath("width"), "set width to a non-negative number", "gameui: node %q override %q width must be non-negative, got %v", nodeID, targetID, *ov.Width)
		}
		if ov.Height != nil && !isNonNegFinite32(*ov.Height) {
			return loaderr.Errorf(ovPath("height"), "set height to a non-negative number", "gameui: node %q override %q height must be non-negative, got %v", nodeID, targetID, *ov.Height)
		}
		if ov.Padding != nil {
			for _, side := range []struct {
				name string
				val  float32
			}{
				{"top", ov.Padding.Top},
				{"right", ov.Padding.Right},
				{"bottom", ov.Padding.Bottom},
				{"left", ov.Padding.Left},
			} {
				if !isNonNegFinite32(side.val) {
					return loaderr.Errorf(ovPath("padding", side.name), "set padding sides to non-negative numbers", "gameui: node %q override %q padding.%s must be non-negative, got %v", nodeID, targetID, side.name, side.val)
				}
			}
		}
		if ov.Spacing != nil && !isNonNegFinite32(*ov.Spacing) {
			return loaderr.Errorf(ovPath("spacing"), "set spacing to a non-negative number", "gameui: node %q override %q spacing must be non-negative, got %v", nodeID, targetID, *ov.Spacing)
		}
		for _, field := range []struct {
			name string
			val  *string
		}{
			{"textKey", ov.TextKey},
			{"placeholderKey", ov.PlaceholderKey},
			{"label", ov.Label},
			{"titleKey", ov.TitleKey},
			{"messageKey", ov.MessageKey},
		} {
			if field.val != nil && *field.val != "" && (strings.TrimSpace(*field.val) != *field.val || strings.IndexFunc(*field.val, unicode.IsControl) >= 0) {
				return loaderr.Errorf(ovPath(field.name), fmt.Sprintf("set %s to a localization key without surrounding spaces or control characters", field.name), "gameui: node %q override %q has invalid %s %q", nodeID, targetID, field.name, *field.val)
			}
		}
		if ov.FocusOrder != nil && *ov.FocusOrder < 0 {
			return loaderr.Errorf(ovPath("focusOrder"), "set focusOrder to a non-negative integer", "gameui: node %q override %q focusOrder must be non-negative, got %d", nodeID, targetID, *ov.FocusOrder)
		}
		if ov.TouchHitSize != nil && !isNonNegFinite32(*ov.TouchHitSize) {
			return loaderr.Errorf(ovPath("touchHitSize"), "set touchHitSize to a non-negative number", "gameui: node %q override %q touchHitSize must be non-negative, got %v", nodeID, targetID, *ov.TouchHitSize)
		}
		if ov.DeviceClasses != nil {
			seenClasses := make(map[DeviceClass]bool, len(*ov.DeviceClasses))
			for i, dc := range *ov.DeviceClasses {
				if !isValidDeviceClass(dc) {
					return loaderr.Errorf(ovPath("deviceClasses", i), "use phone, tablet, desktop, or ultrawide", "gameui: node %q override %q has unknown deviceClass %q", nodeID, targetID, dc)
				}
				if seenClasses[dc] {
					return loaderr.Errorf(ovPath("deviceClasses", i), "list each deviceClass at most once", "gameui: node %q override %q repeats deviceClass %q", nodeID, targetID, dc)
				}
				seenClasses[dc] = true
			}
		}
		for _, pathField := range []struct {
			name string
			val  *string
		}{
			{"sprite", ov.Sprite},
			{"under", ov.Under},
			{"progress", ov.Progress},
			{"over", ov.Over},
		} {
			if pathField.val != nil && *pathField.val != "" && (strings.TrimSpace(*pathField.val) != *pathField.val || strings.IndexFunc(*pathField.val, unicode.IsControl) >= 0) {
				return loaderr.Errorf(ovPath(pathField.name), fmt.Sprintf("set %s to a project-relative path without surrounding spaces or control characters", pathField.name), "gameui: node %q override %q has invalid %s path %q", nodeID, targetID, pathField.name, *pathField.val)
			}
		}
		if ov.SpriteFrame != nil && *ov.SpriteFrame != "" && (strings.TrimSpace(*ov.SpriteFrame) != *ov.SpriteFrame || strings.IndexFunc(*ov.SpriteFrame, unicode.IsControl) >= 0) {
			return loaderr.Errorf(ovPath("spriteFrame"), "set spriteFrame to an atlas frame name without surrounding spaces or control characters", "gameui: node %q override %q has invalid spriteFrame %q", nodeID, targetID, *ov.SpriteFrame)
		}
		if ov.Scale != nil && !isValidImageScale(*ov.Scale) {
			return loaderr.Errorf(ovPath("scale"), "use one of simple, nine_slice, or tile", "gameui: node %q override %q has unknown scale %q", nodeID, targetID, *ov.Scale)
		}
		if ov.SpriteCount != nil && *ov.SpriteCount < 0 {
			return loaderr.Errorf(ovPath("spriteCount"), "set spriteCount to a non-negative integer", "gameui: node %q override %q spriteCount must be non-negative, got %d", nodeID, targetID, *ov.SpriteCount)
		}
		if ov.Min != nil && !isFinite32(*ov.Min) {
			return loaderr.Errorf(ovPath("min"), "set min to a finite number", "gameui: node %q override %q min must be finite, got %v", nodeID, targetID, *ov.Min)
		}
		if ov.Max != nil && !isFinite32(*ov.Max) {
			return loaderr.Errorf(ovPath("max"), "set max to a finite number", "gameui: node %q override %q max must be finite, got %v", nodeID, targetID, *ov.Max)
		}
		if ov.Min != nil && ov.Max != nil && *ov.Min >= *ov.Max {
			return loaderr.Errorf(ovPath("max"), "set max greater than min", "gameui: node %q override %q range [%v, %v] requires min < max", nodeID, targetID, *ov.Min, *ov.Max)
		}
		if ov.Step != nil && !isNonNegFinite32(*ov.Step) {
			return loaderr.Errorf(ovPath("step"), "set step to a non-negative finite number (0 defaults to (max - min) / 10)", "gameui: node %q override %q step must be non-negative, got %v", nodeID, targetID, *ov.Step)
		}
		if ov.Value != nil && !isFinite32(*ov.Value) {
			return loaderr.Errorf(ovPath("value"), "set value to a finite number", "gameui: node %q override %q value must be finite, got %v", nodeID, targetID, *ov.Value)
		}
		if ov.Style != nil && *ov.Style != "" {
			if _, ok := ParseToggleStyle(*ov.Style); !ok {
				return loaderr.Errorf(ovPath("style"), "use checkbox or switch", "gameui: node %q override %q has unknown style %q", nodeID, targetID, *ov.Style)
			}
		}
		if ov.Variation != nil && *ov.Variation != "" && !validVariationName(*ov.Variation) {
			return loaderr.Errorf(ovPath("variation"), "set variation to a theme variation name without surrounding spaces or control characters", "gameui: node %q override %q has invalid variation %q", nodeID, targetID, *ov.Variation)
		}
		if ov.Group != nil && *ov.Group != "" && (strings.TrimSpace(*ov.Group) != *ov.Group || strings.IndexFunc(*ov.Group, unicode.IsControl) >= 0) {
			return loaderr.Errorf(ovPath("group"), "set group to a radio group name without surrounding spaces or control characters", "gameui: node %q override %q has invalid group %q", nodeID, targetID, *ov.Group)
		}
		if ov.FontSize != nil && !isNonNegFinite32(*ov.FontSize) {
			return loaderr.Errorf(ovPath("fontSize"), "set fontSize to a non-negative number", "gameui: node %q override %q fontSize must be non-negative, got %v", nodeID, targetID, *ov.FontSize)
		}
		for _, colorField := range []struct {
			name string
			val  *string
		}{
			{"fillColor", ov.FillColor},
			{"textColor", ov.TextColor},
			{"outlineColor", ov.OutlineColor},
			{"shadowColor", ov.ShadowColor},
			{"background", ov.Background},
		} {
			if colorField.val != nil && *colorField.val != "" {
				if _, err := csscolor.Parse(*colorField.val); err != nil {
					return loaderr.Errorf(ovPath(colorField.name), fmt.Sprintf("write %s as a valid CSS color such as #ffffff or rgba(16,18,22,0.78)", colorField.name), "gameui: node %q override %q invalid %s %q: %v", nodeID, targetID, colorField.name, *colorField.val, err)
				}
			}
		}
		if ov.Outline != nil && !isNonNegFinite32(*ov.Outline) {
			return loaderr.Errorf(ovPath("outline"), "set outline to a non-negative number", "gameui: node %q override %q outline must be non-negative, got %v", nodeID, targetID, *ov.Outline)
		}
		if ov.Shadow != nil {
			if !isFinite32(ov.Shadow.X) {
				return loaderr.Errorf(ovPath("shadow", "x"), "set shadow.x to a finite number", "gameui: node %q override %q shadow.x must be finite", nodeID, targetID)
			}
			if !isFinite32(ov.Shadow.Y) {
				return loaderr.Errorf(ovPath("shadow", "y"), "set shadow.y to a finite number", "gameui: node %q override %q shadow.y must be finite", nodeID, targetID)
			}
		}
		if ov.ShadowBlur != nil && !isNonNegFinite32(*ov.ShadowBlur) {
			return loaderr.Errorf(ovPath("shadowBlur"), "set shadowBlur to a non-negative number", "gameui: node %q override %q shadowBlur must be non-negative, got %v", nodeID, targetID, *ov.ShadowBlur)
		}
		if ov.Wrap != nil && *ov.Wrap != "" {
			if _, ok := text.ParseWrap(*ov.Wrap); !ok {
				return loaderr.Errorf(ovPath("wrap"), "use none, word, word_smart, or arbitrary", "gameui: node %q override %q has unknown wrap %q", nodeID, targetID, *ov.Wrap)
			}
		}
		if ov.Overrun != nil && *ov.Overrun != "" {
			if !isValidScreenOverrun(*ov.Overrun) {
				return loaderr.Errorf(ovPath("overrun"), "use clip, ellipsis, or word_ellipsis", "gameui: node %q override %q has unknown overrun %q", nodeID, targetID, *ov.Overrun)
			}
		}
		if ov.MaxLines != nil && *ov.MaxLines < 0 {
			return loaderr.Errorf(ovPath("maxLines"), "set maxLines to a non-negative integer", "gameui: node %q override %q maxLines must be non-negative, got %d", nodeID, targetID, *ov.MaxLines)
		}
		if ov.CornerRadius != nil && !isNonNegFinite32(*ov.CornerRadius) {
			return loaderr.Errorf(ovPath("cornerRadius"), "set cornerRadius to a non-negative number", "gameui: node %q override %q cornerRadius must be non-negative, got %v", nodeID, targetID, *ov.CornerRadius)
		}
		if ov.Alpha != nil && (!isFinite32(*ov.Alpha) || *ov.Alpha < 0 || *ov.Alpha > 1) {
			return loaderr.Errorf(ovPath("alpha"), "set alpha to a finite number between 0 and 1", "gameui: node %q override %q alpha must be in [0, 1], got %v", nodeID, targetID, *ov.Alpha)
		}
		if ov.ScaleX != nil && !isFinite32(*ov.ScaleX) {
			return loaderr.Errorf(ovPath("scaleX"), "set scaleX to a finite number", "gameui: node %q override %q scaleX must be finite", nodeID, targetID)
		}
		if ov.ScaleY != nil && !isFinite32(*ov.ScaleY) {
			return loaderr.Errorf(ovPath("scaleY"), "set scaleY to a finite number", "gameui: node %q override %q scaleY must be finite", nodeID, targetID)
		}
		if ov.Rotation != nil && !isFinite32(*ov.Rotation) {
			return loaderr.Errorf(ovPath("rotation"), "set rotation to a finite angle in radians", "gameui: node %q override %q rotation must be finite", nodeID, targetID)
		}
		if ov.Pivot != nil {
			if !isFinite32(ov.Pivot.X) {
				return loaderr.Errorf(ovPath("pivot", "x"), "set pivot.x to a finite number", "gameui: node %q override %q pivot.x must be finite", nodeID, targetID)
			}
			if !isFinite32(ov.Pivot.Y) {
				return loaderr.Errorf(ovPath("pivot", "y"), "set pivot.y to a finite number", "gameui: node %q override %q pivot.y must be finite", nodeID, targetID)
			}
		}
		if ov.Material != nil {
			if err := validateScreenMaterial(nodeID+"/"+targetID, ov.Material, ovPath); err != nil {
				return err
			}
		}
		if ov.Backdrop != nil {
			if err := validateScreenBackdrop(nodeID+"/"+targetID, ov.Backdrop, ovPath); err != nil {
				return err
			}
		}
		if ov.Scene != nil && *ov.Scene != "" && !validScreenAssetPath(*ov.Scene) {
			return loaderr.Errorf(ovPath("scene"), "set scene to a slash-separated project-relative path such as scenes/hero.scene.yaml", "gameui: node %q override %q has invalid scene path %q", nodeID, targetID, *ov.Scene)
		}
		if ov.Camera != nil {
			if err := validateScreenCamera3D(nodeID+"/"+targetID, ov.Camera, ovPath); err != nil {
				return err
			}
		}
		if ov.RenderMode != nil {
			if _, ok := ParseSubViewport3DMode(*ov.RenderMode); *ov.RenderMode == "" || !ok {
				return loaderr.Errorf(ovPath("renderMode"), "use one of auto, gpu, or software", "gameui: node %q override %q has unknown renderMode %q", nodeID, targetID, *ov.RenderMode)
			}
		}
		if ov.UpdateMode != nil {
			if _, ok := ParseSubViewport3DUpdateMode(*ov.UpdateMode); *ov.UpdateMode == "" || !ok {
				return loaderr.Errorf(ovPath("updateMode"), "use on_demand or always", "gameui: node %q override %q has unknown updateMode %q", nodeID, targetID, *ov.UpdateMode)
			}
		}
		if ov.RefreshRate != nil && !isNonNegFinite32(*ov.RefreshRate) {
			return loaderr.Errorf(ovPath("refreshRate"), "set refreshRate to a non-negative finite rate in Hz", "gameui: node %q override %q refreshRate must be non-negative, got %v", nodeID, targetID, *ov.RefreshRate)
		}
		if ov.Interaction != nil {
			if _, ok := ParseSubViewport3DInteraction(*ov.Interaction); *ov.Interaction == "" || !ok {
				return loaderr.Errorf(ovPath("interaction"), "use one of none, turntable, or orbit", "gameui: node %q override %q has unknown interaction %q", nodeID, targetID, *ov.Interaction)
			}
		}
		if ov.MSAA != nil && !parseSubViewport3DMSAA(*ov.MSAA) {
			return loaderr.Errorf(ovPath("msaa"), "set msaa to 0, 1, 2, or 4", "gameui: node %q override %q msaa must be 0, 1, 2, or 4, got %d", nodeID, targetID, *ov.MSAA)
		}
	}
	return nil
}

func validateScreenNodeFields(n *ScreenNodeDoc, effType ScreenNodeType, fieldPath func(...any) string, depth int, parentClasses deviceClassFilter, seenFocus map[int]string, seenGroupChecked map[string]string) (deviceClassFilter, error) {
	fail := func(err error) (deviceClassFilter, error) {
		return deviceClassFilter{}, err
	}
	if effType == NodeControllerReconnect {
		if depth != 0 {
			return fail(loaderr.Errorf(fieldPath("type"), "move the controller_reconnect overlay to the top-level nodes list", "gameui: controller_reconnect node %q must be top-level", n.ID))
		}
		for _, field := range []struct {
			name string
			set  bool
		}{
			{"anchor", n.Anchor != ""},
			{"offset", n.Offset != nil},
			{"safeArea", n.SafeArea != nil},
			{"width", n.Width != 0},
			{"height", n.Height != 0},
			{"deviceClasses", len(n.DeviceClasses) != 0},
			{"background", n.Background != ""},
			{"alpha", n.Alpha != nil},
			{"scaleX", n.ScaleX != nil},
			{"scaleY", n.ScaleY != nil},
			{"rotation", n.Rotation != 0},
			{"pivot", n.Pivot != nil},
			{"material", n.Material != nil},
			{"backdrop", n.Backdrop != nil},
			{"scene", n.Scene != ""},
			{"camera", n.Camera != nil},
			{"renderMode", n.RenderMode != ""},
			{"updateMode", n.UpdateMode != ""},
			{"refreshRate", n.RefreshRate != 0},
			{"interaction", n.Interaction != ""},
			{"transparentBackground", n.TransparentBackground},
			{"msaa", n.MSAA != 0},
			{"states", len(n.States) > 0},
		} {
			if field.set {
				return fail(loaderr.Errorf(fieldPath(field.name), fmt.Sprintf("remove %s; the reconnect panel covers the host view", field.name), "gameui: controller_reconnect node %q does not support %s", n.ID, field.name))
			}
		}
	}
	for _, field := range []struct{ name, value string }{
		{"titleKey", n.TitleKey},
		{"messageKey", n.MessageKey},
		{"promptAction", n.PromptAction},
	} {
		if field.value == "" {
			continue
		}
		if effType != NodeControllerReconnect {
			return fail(loaderr.Errorf(fieldPath(field.name), fmt.Sprintf("remove %s; it belongs on controller_reconnect nodes", field.name), "gameui: node %q of type %q does not support %s", n.ID, effType, field.name))
		}
		if strings.TrimSpace(field.value) != field.value || strings.IndexFunc(field.value, unicode.IsControl) >= 0 {
			return fail(loaderr.Errorf(fieldPath(field.name), fmt.Sprintf("remove surrounding spaces and control characters from %s", field.name), "gameui: node %q has invalid %s %q", n.ID, field.name, field.value))
		}
	}
	if n.Anchor != "" && !isValidAnchor(n.Anchor) {
		return fail(loaderr.Errorf(fieldPath("anchor"), "use one of top_left, top_center, top_right, center_left, center, center_right, bottom_left, bottom_center, bottom_right, or fill", "gameui: node %q has unknown anchor %q", n.ID, n.Anchor))
	}
	if n.Offset != nil {
		if !isFinite32(n.Offset.X) {
			return fail(loaderr.Errorf(fieldPath("offset", "x"), "set offset.x to a finite number", "gameui: node %q offset.x must be finite", n.ID))
		}
		if !isFinite32(n.Offset.Y) {
			return fail(loaderr.Errorf(fieldPath("offset", "y"), "set offset.y to a finite number", "gameui: node %q offset.y must be finite", n.ID))
		}
	}
	if n.SizeMode != "" {
		if !nodeSupportsSizeMode(effType) {
			return fail(loaderr.Errorf(fieldPath("sizeMode"), "remove sizeMode; only label and button nodes support sizeMode", "gameui: node %q of type %q does not support sizeMode", n.ID, effType))
		}
		if n.SizeMode != SizeFixed && n.SizeMode != SizeFitText {
			return fail(loaderr.Errorf(fieldPath("sizeMode"), "use fixed or fit_text", "gameui: node %q has unknown sizeMode %q", n.ID, n.SizeMode))
		}
	}
	if !isNonNegFinite32(n.Width) {
		return fail(loaderr.Errorf(fieldPath("width"), "set width to a non-negative number", "gameui: node %q width must be non-negative, got %v", n.ID, n.Width))
	}
	if !isNonNegFinite32(n.Height) {
		return fail(loaderr.Errorf(fieldPath("height"), "set height to a non-negative number", "gameui: node %q height must be non-negative, got %v", n.ID, n.Height))
	}
	if n.Padding != nil {
		if !nodeSupportsPadding(effType) {
			return fail(loaderr.Errorf(fieldPath("padding"), "remove padding; only vbox, hbox, grid, flow, aspect_box, scroll, tabs, label, button, prompt, action_bar, text_field, and list nodes support padding", "gameui: node %q of type %q does not support padding", n.ID, effType))
		}
		for _, side := range []struct {
			name string
			val  float32
		}{
			{"top", n.Padding.Top},
			{"right", n.Padding.Right},
			{"bottom", n.Padding.Bottom},
			{"left", n.Padding.Left},
		} {
			if !isNonNegFinite32(side.val) {
				return fail(loaderr.Errorf(fieldPath("padding", side.name), "set padding sides to non-negative numbers", "gameui: node %q padding.%s must be non-negative, got %v", n.ID, side.name, side.val))
			}
		}
	}
	if n.Spacing != 0 && !nodeSupportsSpacing(effType) {
		return fail(loaderr.Errorf(fieldPath("spacing"), "remove spacing; only vbox, hbox, grid, flow, tabs, sprite_row, prompt, action_bar, and list nodes support spacing", "gameui: node %q of type %q does not support spacing", n.ID, effType))
	}
	if !isNonNegFinite32(n.Spacing) {
		return fail(loaderr.Errorf(fieldPath("spacing"), "set spacing to a non-negative number", "gameui: node %q spacing must be non-negative, got %v", n.ID, n.Spacing))
	}
	if n.HSpacing != 0 && effType != NodeGrid {
		return fail(loaderr.Errorf(fieldPath("hSpacing"), "remove hSpacing; only grid nodes support hSpacing", "gameui: node %q of type %q does not support hSpacing", n.ID, effType))
	}
	if !isNonNegFinite32(n.HSpacing) {
		return fail(loaderr.Errorf(fieldPath("hSpacing"), "set hSpacing to a non-negative number", "gameui: node %q hSpacing must be non-negative, got %v", n.ID, n.HSpacing))
	}
	if n.VSpacing != 0 && effType != NodeGrid {
		return fail(loaderr.Errorf(fieldPath("vSpacing"), "remove vSpacing; only grid nodes support vSpacing", "gameui: node %q of type %q does not support vSpacing", n.ID, effType))
	}
	if !isNonNegFinite32(n.VSpacing) {
		return fail(loaderr.Errorf(fieldPath("vSpacing"), "set vSpacing to a non-negative number", "gameui: node %q vSpacing must be non-negative, got %v", n.ID, n.VSpacing))
	}
	if n.LineSpacing != 0 && effType != NodeFlow {
		return fail(loaderr.Errorf(fieldPath("lineSpacing"), "remove lineSpacing; only flow nodes support lineSpacing", "gameui: node %q of type %q does not support lineSpacing", n.ID, effType))
	}
	if !isNonNegFinite32(n.LineSpacing) {
		return fail(loaderr.Errorf(fieldPath("lineSpacing"), "set lineSpacing to a non-negative number", "gameui: node %q lineSpacing must be non-negative, got %v", n.ID, n.LineSpacing))
	}
	if n.Justify != "" {
		if effType != NodeFlow {
			return fail(loaderr.Errorf(fieldPath("justify"), "remove justify; only flow nodes support justify", "gameui: node %q of type %q does not support justify", n.ID, effType))
		}
		if _, ok := ParseJustify(n.Justify); !ok {
			return fail(loaderr.Errorf(fieldPath("justify"), "use one of start, center, end, or space_between", "gameui: node %q has unknown justify %q", n.ID, n.Justify))
		}
	}
	if n.Ratio != 0 && effType != NodeAspectBox {
		return fail(loaderr.Errorf(fieldPath("ratio"), "remove ratio; only aspect_box nodes support ratio", "gameui: node %q of type %q does not support ratio", n.ID, effType))
	}
	if !isNonNegFinite32(n.Ratio) {
		return fail(loaderr.Errorf(fieldPath("ratio"), "set ratio to a positive width/height number", "gameui: node %q ratio must be positive, got %v", n.ID, n.Ratio))
	}
	if n.Stretch != "" {
		if effType != NodeAspectBox {
			return fail(loaderr.Errorf(fieldPath("stretch"), "remove stretch; only aspect_box nodes support stretch", "gameui: node %q of type %q does not support stretch", n.ID, effType))
		}
		if _, ok := ParseAspectStretch(n.Stretch); !ok {
			return fail(loaderr.Errorf(fieldPath("stretch"), "use one of fit, cover, width_controls_height, or height_controls_width", "gameui: node %q has unknown stretch %q", n.ID, n.Stretch))
		}
	}
	if effType != NodeScroll {
		if n.Vertical != nil {
			return fail(loaderr.Errorf(fieldPath("vertical"), "remove vertical; only scroll nodes support vertical", "gameui: node %q of type %q does not support vertical", n.ID, effType))
		}
		if n.Horizontal {
			return fail(loaderr.Errorf(fieldPath("horizontal"), "remove horizontal; only scroll nodes support horizontal", "gameui: node %q of type %q does not support horizontal", n.ID, effType))
		}
		if n.Inertia != nil {
			return fail(loaderr.Errorf(fieldPath("inertia"), "remove inertia; only scroll nodes support inertia", "gameui: node %q of type %q does not support inertia", n.ID, effType))
		}
		if n.ScrollbarVisible != "" {
			return fail(loaderr.Errorf(fieldPath("scrollbarVisible"), "remove scrollbarVisible; only scroll nodes support scrollbarVisible", "gameui: node %q of type %q does not support scrollbarVisible", n.ID, effType))
		}
	} else {
		if n.Vertical != nil && !*n.Vertical && !n.Horizontal {
			return fail(loaderr.Errorf(fieldPath("vertical"), "enable vertical or horizontal scrolling on scroll nodes", "gameui: scroll node %q must enable at least one axis (vertical or horizontal)", n.ID))
		}
		if n.ScrollbarVisible != "" {
			if _, ok := ParseScrollbarVisibility(n.ScrollbarVisible); !ok {
				return fail(loaderr.Errorf(fieldPath("scrollbarVisible"), "use one of auto, always, or never", "gameui: node %q has unknown scrollbarVisible %q", n.ID, n.ScrollbarVisible))
			}
		}
	}
	if effType != NodeTabs {
		if len(n.Tabs) > 0 {
			return fail(loaderr.Errorf(fieldPath("tabs"), "remove tabs; only tabs nodes support tabs", "gameui: node %q of type %q does not support tabs", n.ID, effType))
		}
		if n.TabHeight != 0 {
			return fail(loaderr.Errorf(fieldPath("tabHeight"), "remove tabHeight; only tabs nodes support tabHeight", "gameui: node %q of type %q does not support tabHeight", n.ID, effType))
		}
		if n.TabSpacing != 0 {
			return fail(loaderr.Errorf(fieldPath("tabSpacing"), "remove tabSpacing; only tabs nodes support tabSpacing", "gameui: node %q of type %q does not support tabSpacing", n.ID, effType))
		}
		if n.Selected != 0 {
			return fail(loaderr.Errorf(fieldPath("selected"), "remove selected; only tabs nodes support selected", "gameui: node %q of type %q does not support selected", n.ID, effType))
		}
	} else {
		if len(n.Tabs) == 0 {
			return fail(loaderr.Errorf(fieldPath("tabs"), "add at least one tab entry with textKey", "gameui: tabs node %q requires at least one tab", n.ID))
		}
		if !isNonNegFinite32(n.TabHeight) {
			return fail(loaderr.Errorf(fieldPath("tabHeight"), "set tabHeight to a non-negative number", "gameui: node %q tabHeight must be non-negative, got %v", n.ID, n.TabHeight))
		}
		if !isNonNegFinite32(n.TabSpacing) {
			return fail(loaderr.Errorf(fieldPath("tabSpacing"), "set tabSpacing to a non-negative number", "gameui: node %q tabSpacing must be non-negative, got %v", n.ID, n.TabSpacing))
		}
		if n.Selected < 0 || n.Selected >= len(n.Tabs) {
			return fail(loaderr.Errorf(fieldPath("selected"), fmt.Sprintf("set selected to a tab index between 0 and %d", len(n.Tabs)-1), "gameui: node %q selected tab %d is out of range [0, %d)", n.ID, n.Selected, len(n.Tabs)))
		}
		for ti, tab := range n.Tabs {
			if tab.TextKey == "" || strings.TrimSpace(tab.TextKey) != tab.TextKey || strings.IndexFunc(tab.TextKey, unicode.IsControl) >= 0 {
				return fail(loaderr.Errorf(fieldPath("tabs", ti, "textKey"), "set textKey to a non-empty localization key without surrounding spaces or control characters", "gameui: node %q tab %d has invalid or missing textKey %q", n.ID, ti, tab.TextKey))
			}
		}
	}
	if n.TextKey != "" {
		if !nodeSupportsText(effType) {
			return fail(loaderr.Errorf(fieldPath("textKey"), "remove textKey; only label, button, rich_label, touch_button, progress_bar, slider, and toggle nodes support textKey", "gameui: node %q of type %q does not support textKey", n.ID, effType))
		}
		if strings.TrimSpace(n.TextKey) != n.TextKey || strings.IndexFunc(n.TextKey, unicode.IsControl) >= 0 {
			return fail(loaderr.Errorf(fieldPath("textKey"), "set textKey to a localization key without surrounding spaces or control characters", "gameui: node %q has invalid textKey %q", n.ID, n.TextKey))
		}
	}
	for _, property := range slices.Sorted(maps.Keys(n.Bind)) {
		source := n.Bind[property]
		if strings.TrimSpace(property) != property || property == "" || strings.IndexFunc(property, unicode.IsControl) >= 0 {
			return fail(loaderr.Errorf(fieldPath("bind", property), "use a non-empty binding property", "gameui: node %q has invalid binding property %q", n.ID, property))
		}
		if strings.TrimSpace(source) != source || source == "" || strings.IndexFunc(source, unicode.IsControl) >= 0 {
			return fail(loaderr.Errorf(fieldPath("bind", property), "set the binding source to a dotted game value path", "gameui: node %q has invalid binding source %q", n.ID, source))
		}
		if !validBindingPath(source) {
			return fail(loaderr.Errorf(fieldPath("bind", property), "use a dotted game value path with non-empty segments", "gameui: node %q has invalid binding source %q", n.ID, source))
		}
		if !bindingPropertySupported(effType, property) {
			return fail(loaderr.Errorf(fieldPath("bind", property), "remove the binding or use a property supported by this node type", "gameui: node %q of type %q does not support binding %q", n.ID, effType, property))
		}
		if property == "text" && n.TextKey != "" {
			return fail(loaderr.Errorf(fieldPath("bind", property), "remove textKey or bind.text; a node takes its text from one source", "gameui: node %q sets both textKey and bind.text", n.ID))
		}
	}
	if n.AccessibleName != "" {
		if strings.TrimSpace(n.AccessibleName) != n.AccessibleName || strings.IndexFunc(n.AccessibleName, unicode.IsControl) >= 0 {
			return fail(loaderr.Errorf(fieldPath("a11yName"), "set a11yName without surrounding spaces or control characters", "gameui: node %q has invalid a11yName %q", n.ID, n.AccessibleName))
		}
	}
	if n.AccessibleDescription != "" {
		if strings.TrimSpace(n.AccessibleDescription) != n.AccessibleDescription || strings.IndexFunc(n.AccessibleDescription, unicode.IsControl) >= 0 {
			return fail(loaderr.Errorf(fieldPath("a11yDescription"), "set a11yDescription without surrounding spaces or control characters", "gameui: node %q has invalid a11yDescription", n.ID))
		}
	}
	if n.PlaceholderKey != "" {
		if effType != NodeTextField {
			return fail(loaderr.Errorf(fieldPath("placeholderKey"), "remove placeholderKey; only text_field nodes support placeholderKey", "gameui: node %q of type %q does not support placeholderKey", n.ID, effType))
		}
		if strings.TrimSpace(n.PlaceholderKey) != n.PlaceholderKey || strings.IndexFunc(n.PlaceholderKey, unicode.IsControl) >= 0 {
			return fail(loaderr.Errorf(fieldPath("placeholderKey"), "set placeholderKey to a localization key without surrounding spaces or control characters", "gameui: node %q has invalid placeholderKey %q", n.ID, n.PlaceholderKey))
		}
	}
	if n.MaxLength != 0 && effType != NodeTextField {
		return fail(loaderr.Errorf(fieldPath("maxLength"), "remove maxLength; only text_field nodes support maxLength", "gameui: node %q of type %q does not support maxLength", n.ID, effType))
	}
	if n.MaxLength < 0 {
		return fail(loaderr.Errorf(fieldPath("maxLength"), "set maxLength to a non-negative integer (0 for unlimited)", "gameui: node %q maxLength must be non-negative, got %d", n.ID, n.MaxLength))
	}
	if n.Keyboard != "" {
		if effType != NodeTextField {
			return fail(loaderr.Errorf(fieldPath("keyboard"), "remove keyboard; only text_field nodes support keyboard", "gameui: node %q of type %q does not support keyboard", n.ID, effType))
		}
		switch n.Keyboard {
		case "text", "number", "email", "url", "ascii":
		default:
			return fail(loaderr.Errorf(fieldPath("keyboard"), "use one of text, number, email, url, or ascii", "gameui: node %q has unknown keyboard %q", n.ID, n.Keyboard))
		}
	}
	if n.Secret && effType != NodeTextField {
		return fail(loaderr.Errorf(fieldPath("secret"), "remove secret; only text_field nodes support secret", "gameui: node %q of type %q does not support secret", n.ID, effType))
	}
	if n.OnSubmit != "" {
		if effType != NodeTextField {
			return fail(loaderr.Errorf(fieldPath("onSubmit"), "remove onSubmit; only text_field nodes support onSubmit", "gameui: node %q of type %q does not support onSubmit", n.ID, effType))
		}
		if !validPromptAction(n.OnSubmit) {
			return fail(loaderr.Errorf(fieldPath("onSubmit"), "set onSubmit to a callback ID without spaces or control characters", "gameui: node %q has invalid onSubmit %q", n.ID, n.OnSubmit))
		}
	}
	if effType == NodePrompt {
		if !validPromptAction(n.Action) {
			return fail(loaderr.Errorf(fieldPath("action"), "name an input action declared in game.yaml", "gameui: node %q has invalid or missing action %q", n.ID, n.Action))
		}
	} else if n.Action != "" || n.Label != "" {
		field := "action"
		if n.Action == "" {
			field = "label"
		}
		return fail(loaderr.Errorf(fieldPath(field), "use action and label on prompt nodes", "gameui: node %q of type %q does not support %s", n.ID, effType, field))
	}
	if n.Label != "" && (strings.TrimSpace(n.Label) != n.Label || strings.IndexFunc(n.Label, unicode.IsControl) >= 0) {
		return fail(loaderr.Errorf(fieldPath("label"), "set label to a localization key without surrounding spaces or control characters", "gameui: node %q has invalid label %q", n.ID, n.Label))
	}
	if effType == NodeActionBar {
		if len(n.Actions) == 0 {
			return fail(loaderr.Errorf(fieldPath("actions"), "list the actions this screen displays", "gameui: node %q requires a non-empty actions list", n.ID))
		}
		seen := make(map[string]bool, len(n.Actions))
		for i, action := range n.Actions {
			if !validPromptAction(action) || seen[action] {
				return fail(loaderr.Errorf(fieldPath("actions", i), "list distinct input actions declared in game.yaml", "gameui: node %q lists an invalid or repeated action %q", n.ID, action))
			}
			seen[action] = true
		}
	} else if len(n.Actions) > 0 {
		return fail(loaderr.Errorf(fieldPath("actions"), "use actions on action_bar nodes", "gameui: node %q of type %q does not support actions", n.ID, effType))
	}
	if effType == NodeCustom {
		if !validPromptAction(n.Kind) {
			return fail(loaderr.Errorf(fieldPath("kind"), "set kind to a non-empty custom widget identifier without spaces or control characters", "gameui: custom node %q has invalid or missing kind %q", n.ID, n.Kind))
		}
	} else if n.Kind != "" {
		return fail(loaderr.Errorf(fieldPath("kind"), "remove kind; only custom nodes support kind", "gameui: node %q of type %q does not support kind", n.ID, effType))
	}
	if n.PointerFilter != "" {
		switch n.PointerFilter {
		case "stop", "pass", "ignore":
		default:
			return fail(loaderr.Errorf(fieldPath("pointerFilter"), "use stop, pass, or ignore", "gameui: node %q has unknown pointerFilter %q", n.ID, n.PointerFilter))
		}
	}
	if n.TooltipKey != "" && (strings.TrimSpace(n.TooltipKey) != n.TooltipKey || strings.IndexFunc(n.TooltipKey, unicode.IsControl) >= 0) {
		return fail(loaderr.Errorf(fieldPath("tooltipKey"), "set tooltipKey to a localization key without surrounding spaces or control characters", "gameui: node %q has invalid tooltipKey %q", n.ID, n.TooltipKey))
	}
	if n.FocusOrder != 0 && !nodeSupportsFocusOrder(effType) {
		return fail(loaderr.Errorf(fieldPath("focusOrder"), "remove focusOrder; only button, touch_button, text_field, slider, toggle, list, scroll, tabs, custom, and viewport3d nodes support focusOrder", "gameui: node %q of type %q does not support focusOrder", n.ID, effType))
	}
	if n.FocusOrder < 0 {
		return fail(loaderr.Errorf(fieldPath("focusOrder"), "set focusOrder to a positive integer (1, 2, ...) or omit it", "gameui: node %q focusOrder must be non-negative, got %d", n.ID, n.FocusOrder))
	}
	if n.FocusOrder > 0 && seenFocus != nil {
		if prev, dup := seenFocus[n.FocusOrder]; dup {
			return fail(loaderr.Errorf(fieldPath("focusOrder"), "give each focus-ordered node a distinct positive focusOrder", "gameui: node %q repeats focusOrder %d already used by %q", n.ID, n.FocusOrder, prev))
		}
		seenFocus[n.FocusOrder] = n.ID
	}
	if n.TouchHitSize != 0 && !nodeSupportsTouchHitSize(effType) {
		return fail(loaderr.Errorf(fieldPath("touchHitSize"), "remove touchHitSize; only button, touch_stick, touch_button, slider, and toggle nodes support touchHitSize", "gameui: node %q of type %q does not support touchHitSize", n.ID, effType))
	}
	if !isNonNegFinite32(n.TouchHitSize) {
		return fail(loaderr.Errorf(fieldPath("touchHitSize"), "set touchHitSize to a non-negative number (at least 44 pt for touch targets)", "gameui: node %q touchHitSize must be non-negative, got %v", n.ID, n.TouchHitSize))
	}
	seenClasses := make(map[DeviceClass]bool, len(n.DeviceClasses))
	for i, dc := range n.DeviceClasses {
		if !isValidDeviceClass(dc) {
			return fail(loaderr.Errorf(fieldPath("deviceClasses", i), "use phone, tablet, desktop, or ultrawide", "gameui: node %q has unknown deviceClass %q", n.ID, dc))
		}
		if seenClasses[dc] {
			return fail(loaderr.Errorf(fieldPath("deviceClasses", i), "list each deviceClass at most once", "gameui: node %q repeats deviceClass %q", n.ID, dc))
		}
		seenClasses[dc] = true
	}
	effClasses := intersectDeviceClasses(parentClasses, n.DeviceClasses)
	if effClasses.isEmpty() {
		return fail(loaderr.Errorf(
			fieldPath("deviceClasses"),
			"remove deviceClasses or include at least one class allowed by the parent node",
			"gameui: node %q deviceClasses %s do not overlap parent deviceClasses %s",
			n.ID, formatDeviceClasses(n.DeviceClasses), formatDeviceClasses(parentClasses.allowed),
		))
	}
	if n.Sprite != "" {
		if !nodeSupportsSprite(effType) {
			return fail(loaderr.Errorf(fieldPath("sprite"), "remove sprite; only sprite_row and image nodes support sprite", "gameui: node %q of type %q does not support sprite", n.ID, effType))
		}
		if strings.TrimSpace(n.Sprite) != n.Sprite || strings.IndexFunc(n.Sprite, unicode.IsControl) >= 0 {
			return fail(loaderr.Errorf(fieldPath("sprite"), "set sprite to a project-relative path such as art/ui/heart.png", "gameui: node %q has invalid sprite path %q", n.ID, n.Sprite))
		}
	}
	if n.SpriteFrame != "" {
		if !nodeSupportsSprite(effType) {
			return fail(loaderr.Errorf(fieldPath("spriteFrame"), "remove spriteFrame; only sprite_row and image nodes support spriteFrame", "gameui: node %q of type %q does not support spriteFrame", n.ID, effType))
		}
		if n.Sprite == "" {
			return fail(loaderr.Errorf(fieldPath("spriteFrame"), "set sprite to the atlas path when spriteFrame is specified", "gameui: node %q sets spriteFrame %q without sprite", n.ID, n.SpriteFrame))
		}
	}
	if n.Scale != "" {
		if effType != NodeImage {
			return fail(loaderr.Errorf(fieldPath("scale"), "remove scale; only image nodes support scale", "gameui: node %q of type %q does not support scale", n.ID, effType))
		}
		if !isValidImageScale(n.Scale) {
			return fail(loaderr.Errorf(fieldPath("scale"), "use one of simple, nine_slice, tile, keep_aspect, keep_aspect_centered, or keep_aspect_covered", "gameui: node %q has unknown scale %q", n.ID, n.Scale))
		}
		if n.Scale == ImageScaleNineSlice && n.Sprite == "" {
			return fail(loaderr.Errorf(fieldPath("scale"), "set sprite to an image or atlas when scale is nine_slice", "gameui: node %q sets scale %q without sprite", n.ID, n.Scale))
		}
	}
	if n.SpriteCount != 0 && effType != NodeSpriteRow {
		return fail(loaderr.Errorf(fieldPath("spriteCount"), "remove spriteCount; only sprite_row nodes support spriteCount", "gameui: node %q of type %q does not support spriteCount", n.ID, effType))
	}
	if n.SpriteCount < 0 {
		return fail(loaderr.Errorf(fieldPath("spriteCount"), "set spriteCount to a non-negative integer", "gameui: node %q spriteCount must be non-negative, got %d", n.ID, n.SpriteCount))
	}
	if effType == NodeList {
		if n.Item == "" {
			return fail(loaderr.Errorf(fieldPath("item"), "set item to a project-relative *.screen.yaml fragment path such as screens/parts/mail_item.screen.yaml", "gameui: list node %q requires an item fragment path", n.ID))
		}
		if !validScreenAssetPath(n.Item) {
			return fail(loaderr.Errorf(fieldPath("item"), "set item to a slash-separated project-relative path such as screens/parts/mail_item.screen.yaml", "gameui: node %q has invalid item path %q", n.ID, n.Item))
		}
		if n.Direction != "" {
			if _, ok := ParseScrollDirection(n.Direction); !ok {
				return fail(loaderr.Errorf(fieldPath("direction"), "use vertical or horizontal", "gameui: node %q has unknown direction %q", n.ID, n.Direction))
			}
		}
		if n.Columns < 0 {
			return fail(loaderr.Errorf(fieldPath("columns"), "set columns to a positive integer (1 or greater), or omit it", "gameui: node %q columns must be at least 1, got %d", n.ID, n.Columns))
		}
		if !isNonNegFinite32(n.ItemHeight) {
			return fail(loaderr.Errorf(fieldPath("itemHeight"), "set itemHeight to a positive number in virtual points, or omit it", "gameui: node %q itemHeight must be positive, got %v", n.ID, n.ItemHeight))
		}
		if !isNonNegFinite32(n.ItemWidth) {
			return fail(loaderr.Errorf(fieldPath("itemWidth"), "set itemWidth to a positive number in virtual points, or omit it", "gameui: node %q itemWidth must be positive, got %v", n.ID, n.ItemWidth))
		}
	} else {
		if n.Item != "" {
			return fail(loaderr.Errorf(fieldPath("item"), "remove item; only list nodes support item", "gameui: node %q of type %q does not support item", n.ID, effType))
		}
		if n.Direction != "" {
			if effType != NodeFlow && effType != NodeSplitContainer {
				return fail(loaderr.Errorf(fieldPath("direction"), "remove direction; only list, flow, and split_container nodes support direction", "gameui: node %q of type %q does not support direction", n.ID, effType))
			}
			if _, ok := ParseScrollDirection(n.Direction); !ok {
				return fail(loaderr.Errorf(fieldPath("direction"), "use vertical or horizontal", "gameui: node %q has unknown direction %q", n.ID, n.Direction))
			}
		}
		if n.Columns != 0 {
			if effType != NodeGrid {
				return fail(loaderr.Errorf(fieldPath("columns"), "remove columns; only list and grid nodes support columns", "gameui: node %q of type %q does not support columns", n.ID, effType))
			}
			if n.Columns < 0 {
				return fail(loaderr.Errorf(fieldPath("columns"), "set columns to a positive integer (1 or greater), or omit it", "gameui: node %q columns must be at least 1, got %d", n.ID, n.Columns))
			}
		}
		if n.ItemHeight != 0 {
			return fail(loaderr.Errorf(fieldPath("itemHeight"), "remove itemHeight; only list nodes support itemHeight", "gameui: node %q of type %q does not support itemHeight", n.ID, effType))
		}
		if n.ItemWidth != 0 {
			return fail(loaderr.Errorf(fieldPath("itemWidth"), "remove itemWidth; only list nodes support itemWidth", "gameui: node %q of type %q does not support itemWidth", n.ID, effType))
		}
		if n.Loop {
			return fail(loaderr.Errorf(fieldPath("loop"), "remove loop; only list nodes support loop", "gameui: node %q of type %q does not support loop", n.ID, effType))
		}
	}
	for _, layer := range []struct {
		name string
		path string
	}{
		{"under", n.Under},
		{"over", n.Over},
		{"progress", n.Progress},
	} {
		if layer.path == "" {
			continue
		}
		if !nodeSupportsImageProgress(effType) {
			return fail(loaderr.Errorf(fieldPath(layer.name), fmt.Sprintf("remove %s; only image_progress nodes support %s", layer.name, layer.name), "gameui: node %q of type %q does not support %s", n.ID, effType, layer.name))
		}
		if strings.TrimSpace(layer.path) != layer.path || strings.IndexFunc(layer.path, unicode.IsControl) >= 0 {
			return fail(loaderr.Errorf(fieldPath(layer.name), "set %s to a project-relative path such as art/ui/bar_fill.png", "gameui: node %q has invalid %s path %q", n.ID, layer.name, layer.path))
		}
	}
	if n.Fill != "" {
		if !nodeSupportsImageProgress(effType) {
			return fail(loaderr.Errorf(fieldPath("fill"), "remove fill; only image_progress nodes support fill", "gameui: node %q of type %q does not support fill", n.ID, effType))
		}
		if _, ok := ParseFillMode(n.Fill); !ok {
			return fail(loaderr.Errorf(fieldPath("fill"), "use one of left_to_right, right_to_left, top_to_bottom, bottom_to_top, center_h, center_v, clockwise, or counter_clockwise", "gameui: node %q has unknown fill %q", n.ID, n.Fill))
		}
	}
	if n.StartAngle != 0 && !nodeSupportsImageProgress(effType) {
		return fail(loaderr.Errorf(fieldPath("startAngle"), "remove startAngle; only image_progress nodes support startAngle", "gameui: node %q of type %q does not support startAngle", n.ID, effType))
	}
	if !isFinite32(n.StartAngle) {
		return fail(loaderr.Errorf(fieldPath("startAngle"), "set startAngle to a finite angle in degrees", "gameui: node %q startAngle must be finite, got %v", n.ID, n.StartAngle))
	}
	if n.Span != 0 && !nodeSupportsImageProgress(effType) {
		return fail(loaderr.Errorf(fieldPath("span"), "remove span; only image_progress nodes support span", "gameui: node %q of type %q does not support span", n.ID, effType))
	}
	if !isNonNegFinite32(n.Span) || n.Span > 360 {
		return fail(loaderr.Errorf(fieldPath("span"), "set span to a sweep between 0 (the default 360) and 360 degrees", "gameui: node %q span must be in [0, 360], got %v", n.ID, n.Span))
	}
	if n.Min != 0 && !nodeSupportsRange(effType) {
		return fail(loaderr.Errorf(fieldPath("min"), "remove min; only image_progress, progress_bar, and slider nodes support min", "gameui: node %q of type %q does not support min", n.ID, effType))
	}
	if !isFinite32(n.Min) {
		return fail(loaderr.Errorf(fieldPath("min"), "set min to a finite number", "gameui: node %q min must be finite, got %v", n.ID, n.Min))
	}
	if n.Max != 0 && !nodeSupportsRange(effType) {
		return fail(loaderr.Errorf(fieldPath("max"), "remove max; only image_progress, progress_bar, and slider nodes support max", "gameui: node %q of type %q does not support max", n.ID, effType))
	}
	if !isFinite32(n.Max) {
		return fail(loaderr.Errorf(fieldPath("max"), "set max to a finite number", "gameui: node %q max must be finite, got %v", n.ID, n.Max))
	}
	if n.Step != 0 && effType != NodeSlider && effType != NodeSpinBox {
		return fail(loaderr.Errorf(fieldPath("step"), "remove step; only slider and spin_box nodes support step", "gameui: node %q of type %q does not support step", n.ID, effType))
	}
	if !isNonNegFinite32(n.Step) {
		return fail(loaderr.Errorf(fieldPath("step"), "set step to a non-negative finite number (0 defaults to (max - min) / 10)", "gameui: node %q step must be non-negative, got %v", n.ID, n.Step))
	}
	if n.Value != 0 && !nodeSupportsRange(effType) {
		return fail(loaderr.Errorf(fieldPath("value"), "remove value; only image_progress, progress_bar, and slider nodes support value", "gameui: node %q of type %q does not support value", n.ID, effType))
	}
	if !isFinite32(n.Value) {
		return fail(loaderr.Errorf(fieldPath("value"), "set value to a finite number", "gameui: node %q value must be finite, got %v", n.ID, n.Value))
	}
	if nodeSupportsRange(effType) {
		lo, hi := n.Min, n.Max
		if lo == 0 && hi == 0 {
			lo, hi = 0, 1
		} else if lo >= hi {
			badField := "max"
			if n.Max == 0 {
				badField = "min"
			}
			return fail(loaderr.Errorf(fieldPath(badField), "set max greater than min (or omit both for the default [0, 1] range)", "gameui: node %q range [%v, %v] requires min < max", n.ID, n.Min, n.Max))
		}
		if n.Value < lo || n.Value > hi {
			return fail(loaderr.Errorf(fieldPath("value"), fmt.Sprintf("set value within [%v, %v]", lo, hi), "gameui: node %q value %v is out of range [%v, %v]", n.ID, n.Value, lo, hi))
		}
	}
	if n.FillColor != "" {
		if effType != NodeProgressBar {
			return fail(loaderr.Errorf(fieldPath("fillColor"), "remove fillColor; only progress_bar nodes support fillColor", "gameui: node %q of type %q does not support fillColor", n.ID, effType))
		}
		if _, err := csscolor.Parse(n.FillColor); err != nil {
			return fail(loaderr.Errorf(fieldPath("fillColor"), "write fillColor as a CSS color such as #e04040 or rgba(224,64,64,1)", "gameui: node %q invalid fillColor %q: %v", n.ID, n.FillColor, err))
		}
	}
	if n.Style != "" {
		if effType != NodeToggle {
			return fail(loaderr.Errorf(fieldPath("style"), "remove style; only toggle nodes support style", "gameui: node %q of type %q does not support style", n.ID, effType))
		}
		if _, ok := ParseToggleStyle(n.Style); !ok {
			return fail(loaderr.Errorf(fieldPath("style"), "use checkbox or switch", "gameui: node %q has unknown style %q", n.ID, n.Style))
		}
	}
	if n.Variation != "" {
		if !nodeSupportsVariation(effType) {
			return fail(loaderr.Errorf(fieldPath("variation"), "remove variation; only styled widget and container nodes support variation", "gameui: node %q of type %q does not support variation", n.ID, effType))
		}
		if !validVariationName(n.Variation) {
			return fail(loaderr.Errorf(fieldPath("variation"), "set variation to a theme variation name without surrounding spaces or control characters", "gameui: node %q has invalid variation %q", n.ID, n.Variation))
		}
	}
	if n.Checked && effType != NodeToggle {
		return fail(loaderr.Errorf(fieldPath("checked"), "remove checked; only toggle nodes support checked", "gameui: node %q of type %q does not support checked", n.ID, effType))
	}
	if n.Group != "" {
		if effType != NodeToggle {
			return fail(loaderr.Errorf(fieldPath("group"), "remove group; only toggle nodes support group", "gameui: node %q of type %q does not support group", n.ID, effType))
		}
		if strings.TrimSpace(n.Group) != n.Group || strings.IndexFunc(n.Group, unicode.IsControl) >= 0 {
			return fail(loaderr.Errorf(fieldPath("group"), "set group to a non-empty radio group name without surrounding spaces or control characters", "gameui: node %q has invalid group %q", n.ID, n.Group))
		}
		if n.Checked && seenGroupChecked != nil {
			if prev, dup := seenGroupChecked[n.Group]; dup {
				return fail(loaderr.Errorf(fieldPath("checked"), "leave checked: true on at most one toggle in the same radio group", "gameui: node %q in radio group %q cannot start checked because %q is already checked", n.ID, n.Group, prev))
			}
			seenGroupChecked[n.Group] = n.ID
		}
	}
	if n.FontSize != 0 && !nodeSupportsFontSize(effType) {
		return fail(loaderr.Errorf(fieldPath("fontSize"), "remove fontSize; this node does not display styled text", "gameui: node %q of type %q does not support fontSize", n.ID, effType))
	}
	if !isNonNegFinite32(n.FontSize) {
		return fail(loaderr.Errorf(fieldPath("fontSize"), "set fontSize to a non-negative number", "gameui: node %q fontSize must be non-negative, got %v", n.ID, n.FontSize))
	}
	if n.TextColor != "" {
		if !nodeSupportsTextColor(effType) {
			return fail(loaderr.Errorf(fieldPath("textColor"), "remove textColor; this node does not display styled text or a thumbstick", "gameui: node %q of type %q does not support textColor", n.ID, effType))
		}
		if _, err := csscolor.Parse(n.TextColor); err != nil {
			return fail(loaderr.Errorf(fieldPath("textColor"), "write textColor as a CSS color such as #ffffff or rgba(255,255,255,0.9)", "gameui: node %q invalid textColor %q: %v", n.ID, n.TextColor, err))
		}
	}
	if n.Outline != 0 && !nodeSupportsTextStyle(effType) {
		return fail(loaderr.Errorf(fieldPath("outline"), "remove outline; this node does not display styled text", "gameui: node %q of type %q does not support outline", n.ID, effType))
	}
	if !isNonNegFinite32(n.Outline) {
		return fail(loaderr.Errorf(fieldPath("outline"), "set outline to a non-negative number", "gameui: node %q outline must be non-negative, got %v", n.ID, n.Outline))
	}
	if n.OutlineColor != "" {
		if !nodeSupportsTextStyle(effType) {
			return fail(loaderr.Errorf(fieldPath("outlineColor"), "remove outlineColor; this node does not display styled text", "gameui: node %q of type %q does not support outlineColor", n.ID, effType))
		}
		if _, err := csscolor.Parse(n.OutlineColor); err != nil {
			return fail(loaderr.Errorf(fieldPath("outlineColor"), "write outlineColor as a CSS color such as #000000 or rgba(0,0,0,0.85)", "gameui: node %q invalid outlineColor %q: %v", n.ID, n.OutlineColor, err))
		}
	}
	if n.Shadow != nil {
		if !nodeSupportsTextStyle(effType) {
			return fail(loaderr.Errorf(fieldPath("shadow"), "remove shadow; this node does not display styled text", "gameui: node %q of type %q does not support shadow", n.ID, effType))
		}
		if !isFinite32(n.Shadow.X) {
			return fail(loaderr.Errorf(fieldPath("shadow", "x"), "set shadow.x to a finite number", "gameui: node %q shadow.x must be finite", n.ID))
		}
		if !isFinite32(n.Shadow.Y) {
			return fail(loaderr.Errorf(fieldPath("shadow", "y"), "set shadow.y to a finite number", "gameui: node %q shadow.y must be finite", n.ID))
		}
	}
	if n.ShadowColor != "" {
		if !nodeSupportsTextStyle(effType) {
			return fail(loaderr.Errorf(fieldPath("shadowColor"), "remove shadowColor; this node does not display styled text", "gameui: node %q of type %q does not support shadowColor", n.ID, effType))
		}
		if _, err := csscolor.Parse(n.ShadowColor); err != nil {
			return fail(loaderr.Errorf(fieldPath("shadowColor"), "write shadowColor as a CSS color such as #00000088 or rgba(0,0,0,0.5)", "gameui: node %q invalid shadowColor %q: %v", n.ID, n.ShadowColor, err))
		}
	}
	if n.ShadowBlur != 0 && !nodeSupportsTextStyle(effType) {
		return fail(loaderr.Errorf(fieldPath("shadowBlur"), "remove shadowBlur; this node does not display styled text", "gameui: node %q of type %q does not support shadowBlur", n.ID, effType))
	}
	if !isNonNegFinite32(n.ShadowBlur) {
		return fail(loaderr.Errorf(fieldPath("shadowBlur"), "set shadowBlur to a non-negative number", "gameui: node %q shadowBlur must be non-negative, got %v", n.ID, n.ShadowBlur))
	}
	if n.Underline && !nodeSupportsTextStyle(effType) {
		return fail(loaderr.Errorf(fieldPath("underline"), "remove underline; this node does not display styled text", "gameui: node %q of type %q does not support underline", n.ID, effType))
	}
	if n.Strike && !nodeSupportsTextStyle(effType) {
		return fail(loaderr.Errorf(fieldPath("strike"), "remove strike; this node does not display styled text", "gameui: node %q of type %q does not support strike", n.ID, effType))
	}
	if n.Wrap != "" {
		if !nodeSupportsTextWrap(effType) {
			return fail(loaderr.Errorf(fieldPath("wrap"), "remove wrap; only label and button nodes support wrap", "gameui: node %q of type %q does not support wrap", n.ID, effType))
		}
		if _, ok := text.ParseWrap(n.Wrap); !ok {
			return fail(loaderr.Errorf(fieldPath("wrap"), "use none, word, word_smart, or arbitrary", "gameui: node %q has unknown wrap %q", n.ID, n.Wrap))
		}
	}
	if n.Overrun != "" {
		if !nodeSupportsTextWrap(effType) {
			return fail(loaderr.Errorf(fieldPath("overrun"), "remove overrun; only label and button nodes support overrun", "gameui: node %q of type %q does not support overrun", n.ID, effType))
		}
		if !isValidScreenOverrun(n.Overrun) {
			return fail(loaderr.Errorf(fieldPath("overrun"), "use clip, ellipsis, or word_ellipsis", "gameui: node %q has unknown overrun %q", n.ID, n.Overrun))
		}
	}
	if n.MaxLines != 0 {
		if !nodeSupportsTextWrap(effType) {
			return fail(loaderr.Errorf(fieldPath("maxLines"), "remove maxLines; only label and button nodes support maxLines", "gameui: node %q of type %q does not support maxLines", n.ID, effType))
		}
		if n.MaxLines < 0 {
			return fail(loaderr.Errorf(fieldPath("maxLines"), "set maxLines to a non-negative integer", "gameui: node %q maxLines must be non-negative, got %d", n.ID, n.MaxLines))
		}
	}
	if n.Background != "" {
		if !nodeSupportsBackground(effType) {
			return fail(loaderr.Errorf(fieldPath("background"), "remove background; image_progress draws its under, progress, and over layers and rich_label draws only its text", "gameui: node %q of type %q does not support background", n.ID, effType))
		}
		if _, err := csscolor.Parse(n.Background); err != nil {
			return fail(loaderr.Errorf(fieldPath("background"), "write background as a CSS color such as #101216 or rgba(16,18,22,0.78)", "gameui: node %q invalid background %q: %v", n.ID, n.Background, err))
		}
	}
	if n.CornerRadius != 0 && !nodeSupportsCornerRadius(effType) {
		return fail(loaderr.Errorf(fieldPath("cornerRadius"), "remove cornerRadius; this node does not draw a rounded background", "gameui: node %q of type %q does not support cornerRadius", n.ID, effType))
	}
	if !isNonNegFinite32(n.CornerRadius) {
		return fail(loaderr.Errorf(fieldPath("cornerRadius"), "set cornerRadius to a non-negative number", "gameui: node %q cornerRadius must be non-negative, got %v", n.ID, n.CornerRadius))
	}
	if n.Alpha != nil && (!isFinite32(*n.Alpha) || *n.Alpha < 0 || *n.Alpha > 1) {
		return fail(loaderr.Errorf(fieldPath("alpha"), "set alpha to a finite number between 0 and 1", "gameui: node %q alpha must be in [0, 1], got %v", n.ID, *n.Alpha))
	}
	if n.ScaleX != nil && !isFinite32(*n.ScaleX) {
		return fail(loaderr.Errorf(fieldPath("scaleX"), "set scaleX to a finite number", "gameui: node %q scaleX must be finite", n.ID))
	}
	if n.ScaleY != nil && !isFinite32(*n.ScaleY) {
		return fail(loaderr.Errorf(fieldPath("scaleY"), "set scaleY to a finite number", "gameui: node %q scaleY must be finite", n.ID))
	}
	if !isFinite32(n.Rotation) {
		return fail(loaderr.Errorf(fieldPath("rotation"), "set rotation to a finite angle in radians", "gameui: node %q rotation must be finite", n.ID))
	}
	if n.Pivot != nil {
		if !isFinite32(n.Pivot.X) {
			return fail(loaderr.Errorf(fieldPath("pivot", "x"), "set pivot.x to a finite number", "gameui: node %q pivot.x must be finite", n.ID))
		}
		if !isFinite32(n.Pivot.Y) {
			return fail(loaderr.Errorf(fieldPath("pivot", "y"), "set pivot.y to a finite number", "gameui: node %q pivot.y must be finite", n.ID))
		}
	}
	if n.Material != nil {
		if !nodeSupportsMaterial(effType) {
			return fail(loaderr.Errorf(fieldPath("material"), "remove material; only container, vbox, hbox, button, progress_bar, image_progress, image, and color_rect nodes support material", "gameui: node %q of type %q does not support material", n.ID, effType))
		}
		if err := validateScreenMaterial(n.ID, n.Material, fieldPath); err != nil {
			return fail(err)
		}
	}
	if n.Backdrop != nil {
		if !nodeSupportsBackdrop(effType) {
			return fail(loaderr.Errorf(fieldPath("backdrop"), "remove backdrop; only container, vbox, hbox, grid, flow, aspect_box, scroll, tabs, button, and color_rect nodes support backdrop", "gameui: node %q of type %q does not support backdrop", n.ID, effType))
		}
		if err := validateScreenBackdrop(n.ID, n.Backdrop, fieldPath); err != nil {
			return fail(err)
		}
	}
	if effType != NodeViewport3D {
		for _, vf := range []struct {
			name string
			set  bool
		}{
			{"scene", n.Scene != ""},
			{"camera", n.Camera != nil},
			{"renderMode", n.RenderMode != ""},
			{"updateMode", n.UpdateMode != ""},
			{"refreshRate", n.RefreshRate != 0},
			{"interaction", n.Interaction != ""},
			{"transparentBackground", n.TransparentBackground},
			{"msaa", n.MSAA != 0},
		} {
			if vf.set {
				return fail(loaderr.Errorf(fieldPath(vf.name), fmt.Sprintf("remove %s; only viewport3d nodes support %s", vf.name, vf.name), "gameui: node %q of type %q does not support %s", n.ID, effType, vf.name))
			}
		}
	} else {
		if n.Scene != "" && !validScreenAssetPath(n.Scene) {
			return fail(loaderr.Errorf(fieldPath("scene"), "set scene to a slash-separated project-relative path such as scenes/hero.scene.yaml", "gameui: node %q has invalid scene path %q", n.ID, n.Scene))
		}
		if n.Camera != nil {
			if err := validateScreenCamera3D(n.ID, n.Camera, fieldPath); err != nil {
				return fail(err)
			}
		}
		if n.RenderMode != "" {
			if _, ok := ParseSubViewport3DMode(n.RenderMode); !ok {
				return fail(loaderr.Errorf(fieldPath("renderMode"), "use one of auto, gpu, or software", "gameui: node %q has unknown renderMode %q", n.ID, n.RenderMode))
			}
		}
		if n.UpdateMode != "" {
			if _, ok := ParseSubViewport3DUpdateMode(n.UpdateMode); !ok {
				return fail(loaderr.Errorf(fieldPath("updateMode"), "use on_demand or always", "gameui: node %q has unknown updateMode %q", n.ID, n.UpdateMode))
			}
		}
		if !isNonNegFinite32(n.RefreshRate) {
			return fail(loaderr.Errorf(fieldPath("refreshRate"), "set refreshRate to a non-negative finite rate in Hz", "gameui: node %q refreshRate must be non-negative, got %v", n.ID, n.RefreshRate))
		}
		if n.Interaction != "" {
			if _, ok := ParseSubViewport3DInteraction(n.Interaction); !ok {
				return fail(loaderr.Errorf(fieldPath("interaction"), "use one of none, turntable, or orbit", "gameui: node %q has unknown interaction %q", n.ID, n.Interaction))
			}
		}
		if !parseSubViewport3DMSAA(n.MSAA) {
			return fail(loaderr.Errorf(fieldPath("msaa"), "set msaa to 0, 1, 2, or 4", "gameui: node %q msaa must be 0, 1, 2, or 4, got %d", n.ID, n.MSAA))
		}
	}
	if n.ClipContents && !nodeSupportsClipContents(effType) {
		return fail(loaderr.Errorf(fieldPath("clipContents"), "remove clipContents; only vbox, hbox, grid, flow, container, and split_container nodes support clipContents", "gameui: node %q of type %q does not support clipContents", n.ID, effType))
	}
	if effType != NodeSplitContainer {
		for _, sf := range []struct {
			name string
			set  bool
		}{
			{"splitRatio", n.SplitRatio != 0},
			{"minFirst", n.MinFirst != 0},
			{"minSecond", n.MinSecond != 0},
			{"grabberWidth", n.GrabberWidth != 0},
			{"draggable", n.Draggable != nil},
			{"collapsed", n.Collapsed},
		} {
			if sf.set {
				return fail(loaderr.Errorf(fieldPath(sf.name), fmt.Sprintf("remove %s; only split_container nodes support %s", sf.name, sf.name), "gameui: node %q of type %q does not support %s", n.ID, effType, sf.name))
			}
		}
	} else {
		if len(n.Children) > 2 {
			return fail(loaderr.Errorf(fieldPath("children"), "provide at most two child panes in split_container", "gameui: split_container node %q accepts at most 2 children, got %d", n.ID, len(n.Children)))
		}
		if !isNonNegFinite32(n.SplitRatio) || n.SplitRatio > 1 {
			return fail(loaderr.Errorf(fieldPath("splitRatio"), "set splitRatio to a number in [0, 1]", "gameui: node %q splitRatio must be in [0, 1], got %v", n.ID, n.SplitRatio))
		}
		if !isNonNegFinite32(n.MinFirst) {
			return fail(loaderr.Errorf(fieldPath("minFirst"), "set minFirst to a non-negative number", "gameui: node %q minFirst must be non-negative, got %v", n.ID, n.MinFirst))
		}
		if !isNonNegFinite32(n.MinSecond) {
			return fail(loaderr.Errorf(fieldPath("minSecond"), "set minSecond to a non-negative number", "gameui: node %q minSecond must be non-negative, got %v", n.ID, n.MinSecond))
		}
		if !isNonNegFinite32(n.GrabberWidth) {
			return fail(loaderr.Errorf(fieldPath("grabberWidth"), "set grabberWidth to a non-negative number", "gameui: node %q grabberWidth must be non-negative, got %v", n.ID, n.GrabberWidth))
		}
	}
	if effType != NodeSpinBox {
		for _, sf := range []struct {
			name string
			set  bool
		}{
			{"precision", n.Precision != 0},
			{"prefix", n.Prefix != ""},
			{"suffix", n.Suffix != ""},
			{"editable", n.Editable != nil},
		} {
			if sf.set {
				return fail(loaderr.Errorf(fieldPath(sf.name), fmt.Sprintf("remove %s; only spin_box nodes support %s", sf.name, sf.name), "gameui: node %q of type %q does not support %s", n.ID, effType, sf.name))
			}
		}
	} else {
		if n.Precision < 0 || n.Precision > 8 {
			return fail(loaderr.Errorf(fieldPath("precision"), "set precision to an integer between 0 and 8", "gameui: node %q precision must be in [0, 8], got %d", n.ID, n.Precision))
		}
	}
	if effType != NodeColorButton {
		if n.ShowAlpha {
			return fail(loaderr.Errorf(fieldPath("showAlpha"), "remove showAlpha; only color_button nodes support showAlpha", "gameui: node %q of type %q does not support showAlpha", n.ID, effType))
		}
		if n.ShowHex {
			return fail(loaderr.Errorf(fieldPath("showHex"), "remove showHex; only color_button nodes support showHex", "gameui: node %q of type %q does not support showHex", n.ID, effType))
		}
	}
	return effClasses, nil
}

func validPromptAction(name string) bool {
	return name != "" && strings.IndexFunc(name, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) < 0
}

func (n ScreenNodeDoc) localizationKey() (field, key string) {
	switch n.Type {
	case NodePrompt:
		return "label", n.Label
	case NodeTextField:
		return "placeholderKey", n.PlaceholderKey
	default:
		return "textKey", n.TextKey
	}
}

func nodeSupportsSizeMode(t ScreenNodeType) bool {
	return t == NodeLabel || t == NodeButton
}

func nodeSupportsPadding(t ScreenNodeType) bool {
	return t == NodeVBox || t == NodeHBox || t == NodeGrid || t == NodeFlow || t == NodeAspectBox || t == NodeScroll || t == NodeTabs || t == NodeSplitContainer || t == NodeLabel || t == NodeButton || t == NodeColorButton || t == NodeSpinBox || t == NodePrompt || t == NodeActionBar || t == NodeTextField || t == NodeList
}

func nodeSupportsClipContents(t ScreenNodeType) bool {
	return t == NodeVBox || t == NodeHBox || t == NodeGrid || t == NodeFlow || t == NodeContainer || t == NodeSplitContainer
}

func nodeSupportsSpacing(t ScreenNodeType) bool {
	return t == NodeVBox || t == NodeHBox || t == NodeGrid || t == NodeFlow || t == NodeTabs || t == NodeSpriteRow || t == NodePrompt || t == NodeActionBar || t == NodeList
}

func nodeSupportsSingleChild(t ScreenNodeType) bool {
	return t == NodeAspectBox || t == NodeScroll
}

func nodeSupportsText(t ScreenNodeType) bool {
	return t == NodeLabel || t == NodeButton || t == NodeTouchButton || t == NodeColorButton || t == NodeProgressBar || t == NodeSlider || t == NodeToggle || t == NodeRichLabel
}

func nodeSupportsTextStyle(t ScreenNodeType) bool {
	return (nodeSupportsText(t) && t != NodeRichLabel) || t == NodePrompt || t == NodeActionBar || t == NodeTextField || t == NodeSpinBox
}

// nodeSupportsFontSize also covers rich_label, which sizes its markup from fontSize but does not draw outline, shadow, underline or strike effects.
func nodeSupportsFontSize(t ScreenNodeType) bool {
	return nodeSupportsTextStyle(t) || t == NodeRichLabel
}

func nodeSupportsTextWrap(t ScreenNodeType) bool {
	return t == NodeLabel || t == NodeButton
}

func isValidScreenOverrun(s string) bool {
	switch s {
	case "clip", "ellipsis", "word_ellipsis":
		return true
	default:
		return false
	}
}

func parseScreenWrap(s string) text.Wrap {
	w, _ := text.ParseWrap(s)
	return w
}

func parseScreenOverrun(s string) text.Overrun {
	o, _ := text.ParseOverrun(s)
	return o
}

// nodeSupportsVariation reports whether a node of type t draws through a Theme.Styles widget type and so takes a variation.
func nodeSupportsVariation(t ScreenNodeType) bool {
	return screenStyleType(t) != ""
}

// screenStyleType returns the Theme.Styles widget type a node of type t draws with, or "" when it draws with none.
func screenStyleType(t ScreenNodeType) string {
	switch t {
	case NodeLabel, NodeRichLabel:
		return StyleTypeLabel
	case NodeButton, NodeColorButton:
		return StyleTypeButton
	case NodeToggle:
		return StyleTypeToggle
	case NodeSlider:
		return StyleTypeSlider
	case NodeList:
		return StyleTypeList
	case NodeProgressBar:
		return StyleTypeProgressBar
	case NodeTextField, NodeSpinBox:
		return StyleTypeTextField
	case NodeVBox, NodeHBox, NodeGrid, NodeFlow, NodeAspectBox, NodeScroll, NodeTabs, NodeSplitContainer, NodeContainer:
		return StyleTypePanel
	}
	return ""
}

func validVariationName(s string) bool {
	return s != "" && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0
}

func nodeSupportsTextColor(t ScreenNodeType) bool {
	return nodeSupportsTextStyle(t) || t == NodeTouchStick || t == NodeRichLabel
}

func nodeSupportsFocusOrder(t ScreenNodeType) bool {
	return isFocusableKind(t)
}

func nodeSupportsTouchHitSize(t ScreenNodeType) bool {
	return t == NodeButton || t == NodeTouchStick || t == NodeTouchButton || t == NodeColorButton || t == NodeSlider || t == NodeToggle
}

func nodeSupportsSprite(t ScreenNodeType) bool {
	return t == NodeSpriteRow || t == NodeImage
}

func nodeSupportsImageProgress(t ScreenNodeType) bool {
	return t == NodeImageProgress
}

func nodeSupportsRange(t ScreenNodeType) bool {
	return t == NodeImageProgress || t == NodeProgressBar || t == NodeSlider || t == NodeSpinBox
}

func nodeSupportsBackground(t ScreenNodeType) bool {
	return t != NodeImageProgress && t != NodeRichLabel
}

func nodeSupportsCornerRadius(t ScreenNodeType) bool {
	return t == NodeVBox || t == NodeHBox || t == NodeGrid || t == NodeFlow || t == NodeAspectBox || t == NodeScroll || t == NodeTabs || t == NodeSplitContainer || t == NodeContainer || t == NodeLabel || t == NodeButton || t == NodeColorButton || t == NodeSpinBox || t == NodeColorRect || t == NodePrompt || t == NodeActionBar || t == NodeTextField || t == NodeList || t == NodeViewport3D
}

func formatDeviceClasses(classes []DeviceClass) string {
	parts := make([]string, len(classes))
	for i, c := range classes {
		parts[i] = string(c)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// IsContainer reports whether t can hold child nodes.
func (t ScreenNodeType) IsContainer() bool {
	return t == NodeVBox || t == NodeHBox || t == NodeGrid || t == NodeFlow || t == NodeSplitContainer || t == NodeContainer
}

func isValidNodeType(t ScreenNodeType) bool {
	switch t {
	case NodeVBox, NodeHBox, NodeGrid, NodeFlow, NodeAspectBox, NodeScroll, NodeTabs, NodeSplitContainer, NodeLabel, NodeButton, NodeRichLabel, NodeSpriteRow, NodeColorRect, NodeTouchStick, NodeTouchButton, NodeContainer, NodeImageProgress, NodeControllerReconnect, NodePrompt, NodeActionBar, NodeTextField, NodeImage, NodeProgressBar, NodeSlider, NodeSpinBox, NodeColorButton, NodeToggle, NodeList, NodeCustom, NodeViewport3D:
		return true
	default:
		return false
	}
}

func isValidImageScale(s ImageScale) bool {
	switch s {
	case ImageScaleSimple, ImageScaleNineSlice, ImageScaleTile, ImageScaleKeepAspect, ImageScaleKeepAspectCentered, ImageScaleKeepAspectCovered:
		return true
	default:
		return false
	}
}

func isValidAnchor(a ScreenAnchor) bool {
	switch a {
	case AnchorTopLeft, AnchorTopCenter, AnchorTopRight,
		AnchorCenterLeft, AnchorCenter, AnchorCenterRight,
		AnchorBottomLeft, AnchorBottomCenter, AnchorBottomRight,
		AnchorFill:
		return true
	default:
		return false
	}
}

func isValidDeviceClass(c DeviceClass) bool {
	switch c {
	case DevicePhone, DeviceTablet, DeviceDesktop, DeviceUltrawide:
		return true
	default:
		return false
	}
}

func deviceClassRank(c DeviceClass) int {
	switch c {
	case DevicePhone:
		return 0
	case DeviceTablet:
		return 1
	case DeviceDesktop:
		return 2
	case DeviceUltrawide:
		return 3
	default:
		return 4
	}
}

func isValidScaleMode(m ScreenScaleMode) bool {
	switch m {
	case ScreenScaleFit, ScreenScaleFill, ScreenScaleStretch, ScreenScaleInteger, ScreenScaleExpand:
		return true
	default:
		return false
	}
}

func isValidOrientation(o ScreenOrientation) bool {
	switch o {
	case ScreenOrientationAny, ScreenOrientationLandscape, ScreenOrientationPortrait:
		return true
	default:
		return false
	}
}

func isFinite32(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}

func isNonNegFinite32(v float32) bool {
	return isFinite32(v) && v >= 0
}

func isPositiveFinite32(v float32) bool {
	return isFinite32(v) && v > 0
}

// validScreenUID matches resource.ValidUID (13 lowercase Crockford base-32 chars) without importing package resource, which imports gameui.
func validScreenUID(s string) bool {
	if len(s) != 13 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'z' || c == 'i' || c == 'l' || c == 'o' || c == 'u') {
			return false
		}
	}
	return true
}

func validScreenAssetPath(p string) bool {
	return fs.ValidPath(p) && p != "." && strings.TrimSpace(p) == p && strings.IndexFunc(p, unicode.IsControl) < 0 && !strings.ContainsRune(p, '\\')
}

// Clone returns a deep copy of doc.
func (doc *ScreenDoc) Clone() *ScreenDoc {
	if doc == nil {
		return nil
	}
	out := *doc
	if len(doc.Animations) > 0 {
		out.Animations = maps.Clone(doc.Animations)
	} else {
		out.Animations = nil
	}
	if len(doc.Nodes) > 0 {
		out.Nodes = make([]ScreenNodeDoc, len(doc.Nodes))
		for i := range doc.Nodes {
			out.Nodes[i] = cloneScreenNode(doc.Nodes[i])
		}
	}
	if len(doc.itemDocs) > 0 {
		out.itemDocs = make(map[string]*ScreenDoc, len(doc.itemDocs))
		for k, v := range doc.itemDocs {
			out.itemDocs[k] = v.Clone()
		}
	} else {
		out.itemDocs = nil
	}
	return &out
}

func cloneScreenNode(n ScreenNodeDoc) ScreenNodeDoc {
	out := n
	out.Actions = slices.Clone(n.Actions)
	if n.Offset != nil {
		off := *n.Offset
		out.Offset = &off
	}
	if n.SafeArea != nil {
		v := *n.SafeArea
		out.SafeArea = &v
	}
	if n.Vertical != nil {
		v := *n.Vertical
		out.Vertical = &v
	}
	if n.Inertia != nil {
		v := *n.Inertia
		out.Inertia = &v
	}
	if n.Draggable != nil {
		v := *n.Draggable
		out.Draggable = &v
	}
	if n.Editable != nil {
		v := *n.Editable
		out.Editable = &v
	}
	if n.Padding != nil {
		pad := *n.Padding
		out.Padding = &pad
	}
	if n.Shadow != nil {
		sh := *n.Shadow
		out.Shadow = &sh
	}
	if n.Alpha != nil {
		v := *n.Alpha
		out.Alpha = &v
	}
	if n.ScaleX != nil {
		v := *n.ScaleX
		out.ScaleX = &v
	}
	if n.ScaleY != nil {
		v := *n.ScaleY
		out.ScaleY = &v
	}
	if n.Pivot != nil {
		p := *n.Pivot
		out.Pivot = &p
	}
	out.Material = cloneScreenMaterial(n.Material)
	out.Backdrop = cloneScreenBackdrop(n.Backdrop)
	out.Camera = cloneScreenCamera3D(n.Camera)
	if len(n.DeviceClasses) > 0 {
		out.DeviceClasses = slices.Clone(n.DeviceClasses)
	}
	if len(n.Bind) > 0 {
		out.Bind = maps.Clone(n.Bind)
	}
	if len(n.Overrides) > 0 {
		out.Overrides = cloneScreenOverrides(n.Overrides)
	} else {
		out.Overrides = nil
	}
	out.States = cloneScreenStates(n.States)
	if n.Child != nil {
		ch := cloneScreenNode(*n.Child)
		out.Child = &ch
	}
	if len(n.Tabs) > 0 {
		out.Tabs = make([]ScreenTabDoc, len(n.Tabs))
		for i, tab := range n.Tabs {
			out.Tabs[i] = tab
			if tab.Child != nil {
				ch := cloneScreenNode(*tab.Child)
				out.Tabs[i].Child = &ch
			}
		}
	}
	if len(n.Children) > 0 {
		out.Children = make([]ScreenNodeDoc, len(n.Children))
		for i := range n.Children {
			out.Children[i] = cloneScreenNode(n.Children[i])
		}
	}
	return out
}

func clonePtrVal[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneScreenOverride(ov ScreenNodeOverride) ScreenNodeOverride {
	out := ScreenNodeOverride{
		SizeMode:              clonePtrVal(ov.SizeMode),
		Width:                 clonePtrVal(ov.Width),
		Height:                clonePtrVal(ov.Height),
		Padding:               clonePtrVal(ov.Padding),
		Spacing:               clonePtrVal(ov.Spacing),
		TextKey:               clonePtrVal(ov.TextKey),
		PlaceholderKey:        clonePtrVal(ov.PlaceholderKey),
		Label:                 clonePtrVal(ov.Label),
		TitleKey:              clonePtrVal(ov.TitleKey),
		MessageKey:            clonePtrVal(ov.MessageKey),
		FocusOrder:            clonePtrVal(ov.FocusOrder),
		TouchHitSize:          clonePtrVal(ov.TouchHitSize),
		Sprite:                clonePtrVal(ov.Sprite),
		SpriteFrame:           clonePtrVal(ov.SpriteFrame),
		Scale:                 clonePtrVal(ov.Scale),
		SpriteCount:           clonePtrVal(ov.SpriteCount),
		Under:                 clonePtrVal(ov.Under),
		Progress:              clonePtrVal(ov.Progress),
		Over:                  clonePtrVal(ov.Over),
		Min:                   clonePtrVal(ov.Min),
		Max:                   clonePtrVal(ov.Max),
		Step:                  clonePtrVal(ov.Step),
		Value:                 clonePtrVal(ov.Value),
		FillColor:             clonePtrVal(ov.FillColor),
		Style:                 clonePtrVal(ov.Style),
		Variation:             clonePtrVal(ov.Variation),
		Checked:               clonePtrVal(ov.Checked),
		Group:                 clonePtrVal(ov.Group),
		FontSize:              clonePtrVal(ov.FontSize),
		TextColor:             clonePtrVal(ov.TextColor),
		Outline:               clonePtrVal(ov.Outline),
		OutlineColor:          clonePtrVal(ov.OutlineColor),
		Shadow:                clonePtrVal(ov.Shadow),
		ShadowColor:           clonePtrVal(ov.ShadowColor),
		ShadowBlur:            clonePtrVal(ov.ShadowBlur),
		Underline:             clonePtrVal(ov.Underline),
		Strike:                clonePtrVal(ov.Strike),
		Wrap:                  clonePtrVal(ov.Wrap),
		Overrun:               clonePtrVal(ov.Overrun),
		MaxLines:              clonePtrVal(ov.MaxLines),
		Background:            clonePtrVal(ov.Background),
		CornerRadius:          clonePtrVal(ov.CornerRadius),
		Alpha:                 clonePtrVal(ov.Alpha),
		ScaleX:                clonePtrVal(ov.ScaleX),
		ScaleY:                clonePtrVal(ov.ScaleY),
		Rotation:              clonePtrVal(ov.Rotation),
		Pivot:                 clonePtrVal(ov.Pivot),
		Material:              cloneScreenMaterial(ov.Material),
		Backdrop:              cloneScreenBackdrop(ov.Backdrop),
		Scene:                 clonePtrVal(ov.Scene),
		Camera:                cloneScreenCamera3D(ov.Camera),
		RenderMode:            clonePtrVal(ov.RenderMode),
		UpdateMode:            clonePtrVal(ov.UpdateMode),
		RefreshRate:           clonePtrVal(ov.RefreshRate),
		Interaction:           clonePtrVal(ov.Interaction),
		TransparentBackground: clonePtrVal(ov.TransparentBackground),
		ClipContents:          clonePtrVal(ov.ClipContents),
		MSAA:                  clonePtrVal(ov.MSAA),
	}
	if ov.DeviceClasses != nil {
		dc := slices.Clone(*ov.DeviceClasses)
		out.DeviceClasses = &dc
	}
	return out
}

func cloneScreenOverrides(ovs map[string]ScreenNodeOverride) map[string]ScreenNodeOverride {
	if len(ovs) == 0 {
		return nil
	}
	out := make(map[string]ScreenNodeOverride, len(ovs))
	for k, v := range ovs {
		out[k] = cloneScreenOverride(v)
	}
	return out
}

func canonicalizeScreenNode(n ScreenNodeDoc) ScreenNodeDoc {
	out := cloneScreenNode(n)
	if out.Offset != nil && *out.Offset == (ScreenOffsetDoc{}) {
		out.Offset = nil
	}
	if out.Padding != nil && *out.Padding == (ScreenPaddingDoc{}) {
		out.Padding = nil
	}
	if out.Shadow != nil && *out.Shadow == (ScreenOffsetDoc{}) {
		out.Shadow = nil
	}
	out.Material = canonicalizeScreenMaterial(out.Material)
	out.Backdrop = canonicalizeScreenBackdrop(out.Backdrop)
	out.Camera = canonicalizeScreenCamera3D(out.Camera)
	if len(out.DeviceClasses) > 1 {
		slices.SortFunc(out.DeviceClasses, func(a, b DeviceClass) int {
			return deviceClassRank(a) - deviceClassRank(b)
		})
	}
	if len(out.Overrides) > 0 {
		for k, ov := range out.Overrides {
			if ov.DeviceClasses != nil && len(*ov.DeviceClasses) > 1 {
				slices.SortFunc(*ov.DeviceClasses, func(a, b DeviceClass) int {
					return deviceClassRank(a) - deviceClassRank(b)
				})
			}
			ov.Material = canonicalizeScreenMaterial(ov.Material)
			ov.Backdrop = canonicalizeScreenBackdrop(ov.Backdrop)
			ov.Camera = canonicalizeScreenCamera3D(ov.Camera)
			out.Overrides[k] = ov
		}
	}
	out.States = canonicalizeScreenStates(out.States)
	if out.Child != nil {
		ch := canonicalizeScreenNode(*out.Child)
		out.Child = &ch
	}
	for i := range out.Tabs {
		if out.Tabs[i].Child != nil {
			ch := canonicalizeScreenNode(*out.Tabs[i].Child)
			out.Tabs[i].Child = &ch
		}
	}
	for i := range out.Children {
		out.Children[i] = canonicalizeScreenNode(out.Children[i])
	}
	return out
}

// EncodeScreen validates doc as an authored screen document and writes it as deterministic 2-space YAML
// prefixed with ScreenSchemaCommentFor(doc.Version). Fragment references (screen) and overrides are written as authored.
// A document EncodeScreen writes loads with ParseScreen and saves back byte-for-byte unchanged.
func EncodeScreen(doc *ScreenDoc) ([]byte, error) {
	if err := validateScreen(doc, false); err != nil {
		return nil, err
	}
	out := doc.Clone()
	for i := range out.Nodes {
		out.Nodes[i] = canonicalizeScreenNode(out.Nodes[i])
	}

	var buf bytes.Buffer
	buf.WriteString(ScreenSchemaCommentFor(out.Version) + "\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(out); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("gameui: encode screen: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("gameui: encode screen: %w", err)
	}
	return buf.Bytes(), nil
}
