package gamewidget

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// MinTouchTargetSize is the minimum touch target diameter in points required on phones and tablets.
	MinTouchTargetSize float32 = 44
	// MinTextContrastRatio is the minimum WCAG 2.1 contrast ratio required for screen text against its fill.
	MinTextContrastRatio float64 = 4.5

	safeAreaOverflowEpsilon float32 = 0.5
)

// ScreenIssueCode identifies the category of a screen check diagnostic.
type ScreenIssueCode string

const (
	// IssueTouchAreaTooSmall flags a touch control whose hit area is below MinTouchTargetSize (44 pt) on phones or tablets.
	IssueTouchAreaTooSmall ScreenIssueCode = "touch_area_too_small"
	// IssueTextOverflow flags a text node whose localized string exceeds its laid-out box width at one or more reference sizes.
	IssueTextOverflow ScreenIssueCode = "text_overflow"
	// IssueTextOverrun warns that a text node's localized string is cut by its configured overrun policy (clip, ellipsis, or word_ellipsis) at one or more reference sizes.
	IssueTextOverrun ScreenIssueCode = "text_overrun"
	// IssueMissingTextKey flags a localization key absent from a project locale table.
	IssueMissingTextKey ScreenIssueCode = "missing_text_key"
	// IssueLowContrast flags text whose contrast ratio against its fill is under 4.5:1.
	IssueLowContrast ScreenIssueCode = "low_contrast"
	// IssueTitleBarOverlap flags a visible HUD or menu node whose laid-out bounds overlap the desktop window controls of a hidden title bar.
	IssueTitleBarOverlap ScreenIssueCode = "title_bar_overlap"
	// IssueOutsideSafeArea flags a visible node whose laid-out bounds extend outside a device viewport's safe area.
	IssueOutsideSafeArea ScreenIssueCode = "outside_safe_area"
	// IssueUnknownCustomKind flags a custom node whose kind is absent from ScreenCheckOptions.Custom.
	IssueUnknownCustomKind ScreenIssueCode = "unknown_custom_kind"
	// IssueUnknownVariation flags a node whose variation ScreenCheckOptions.Theme does not define, names a widget type, or extends another widget type than the node's.
	IssueUnknownVariation ScreenIssueCode = "unknown_variation"
)

// ScreenIssueSeverity classifies whether a ScreenIssue is an error or a warning.
type ScreenIssueSeverity uint8

const (
	// SeverityError marks a check failure that should fail game check. This is the zero value.
	SeverityError ScreenIssueSeverity = iota
	// SeverityWarning marks a non-fatal diagnostic (such as localized text cut by overrun).
	SeverityWarning
)

// ScreenIssue is one problem CheckScreen finds in a ScreenDoc.
type ScreenIssue struct {
	// Code classifies the issue.
	Code ScreenIssueCode
	// Severity reports whether the issue is an error (SeverityError) or a warning (SeverityWarning).
	Severity ScreenIssueSeverity
	// NodeID is the ScreenNodeDoc.ID at fault.
	NodeID string
	// NodePath holds the YAML path steps from the document root to the offending node or field (for example ["nodes", "3", "textKey"]).
	NodePath []string
	// Locale is the BCP-47 locale tag involved, when the issue is locale-specific.
	Locale string
	// State names the non-default state value where the issue was found (for example "mail_row.read=read"), or is empty for the default state.
	State string
	// Devices names the reference device profiles involved, when the issue is device-specific.
	Devices []string
	// Message describes the issue for diagnostics and UI panels.
	Message string
}

// ScreenCheckOptions configures CheckScreen.
type ScreenCheckOptions struct {
	// TextScale is the largest text scale the game supports. When it is above the theme's own scale, text overflow is checked at both scales, and an overflow that only appears at the larger one names that scale in its message. It is clamped to [MinTextScale, MaxTextScale]; 0 checks the theme's scale only.
	TextScale float32
	// Locales maps normalized locale tags to their message string maps (for example from l10n.StringTable.Strings).
	Locales map[string]map[string]string
	// Plurals optionally maps normalized locale tags to their CLDR plural entries (for example from l10n.StringTable.Plurals).
	Plurals map[string]map[string]l10n.PluralForms
	// Samples optionally supplies sample values used to expand {placeholder} tokens
	// in localized templates before CheckScreen measures text width.
	//
	// Lookup precedence for a placeholder named "name" inside localization key "k":
	//  1. Samples["k.name"] (per-key placeholder override, preserving localized surrounding text);
	//  2. Samples["name"] (global placeholder sample);
	//  3. PlaceholderSample (or DefaultPlaceholderSample when PlaceholderSample is empty).
	//
	// Inline ICU plural # tokens resolve against their enclosing plural variable name using the same precedence.
	Samples map[string]string
	// PlaceholderSample overrides the fallback replacement text for any placeholder
	// not found in Samples. When empty, DefaultPlaceholderSample ("WWWWWW") is used
	// so a long placeholder identifier name alone does not cause a false text_overflow.
	PlaceholderSample string
	// Devices optionally overrides the reference device profiles; empty uses the default reference profiles for the screen's orientation (landscape ReferenceDevicesFor and/or portrait PortraitReferenceDevicesFor).
	Devices []DeviceProfile
	// Orientation optionally overrides ScreenDoc.Orientation when Devices is empty: "any" checks both landscape and portrait reference profiles, "landscape" checks landscape profiles only, and "portrait" checks portrait profiles only. Empty uses doc.EffectiveOrientation() (default "any").
	Orientation ScreenOrientation
	// Theme optionally overrides the theme used for default text/button colors, theme styles and text measurement. When set, nodes' variations are checked against its Styles; when nil, they are not checked.
	Theme *Theme
	// FallbackBackdrop is the backdrop color used to composite translucent fills when no opaque ancestor fill exists (defaults to #101216).
	FallbackBackdrop core.Color
	// PromptFallback returns the readable binding prefix rendered before a prompt's localized label when no prompt icon is available. It is called with the prompt action name. A nil function checks only the localized label.
	PromptFallback func(action string) string
	// Custom optionally supplies custom widget builders so CheckScreen can verify custom node kinds and measure custom widgets during layout checks.
	// When non-nil, any custom node whose kind is missing or nil is reported as IssueUnknownCustomKind.
	Custom map[string]func(ScreenNodeDoc) CustomWidget
}

type flatScreenNode struct {
	doc            ScreenNodeDoc
	path           []string
	parentIdx      int
	effectiveDC    deviceClassFilter
	inheritedBG    core.Color
	hasAncBG       bool
	isRootCanvas   bool
	insideScroll   bool
	hidden         bool
	overridePaths  map[string][]string
	activeOvFields map[string]bool
}

type checkStatePass struct {
	ownerID string
	setName string
	valName string
	label   string
}

type resolvedCheckOverride struct {
	ov           ScreenNodeOverrideDoc
	fieldPaths   map[string][]string
	activeFields map[string]bool
}

type checkIssueKey struct {
	code   ScreenIssueCode
	nodeID string
	locale string
}

type checkMissingKey struct {
	nodeID string
	field  string
	key    string
	locale string
}

func resolveCheckStateOverrides(doc *ScreenDoc, pass checkStatePass) map[string]*resolvedCheckOverride {
	out := make(map[string]*resolvedCheckOverride)
	var walkOne func(n *ScreenNodeDoc, np []string)
	walkList := func(nodes []ScreenNodeDoc, prefix []string) {
		for i := range nodes {
			np := make([]string, 0, len(prefix)+1)
			np = append(np, prefix...)
			np = append(np, strconv.Itoa(i))
			walkOne(&nodes[i], np)
		}
	}
	walkOne = func(n *ScreenNodeDoc, np []string) {
		if len(n.States) > 0 {
			for _, setName := range slices.Sorted(maps.Keys(n.States)) {
				set := n.States[setName]
				valName := set.Default
				isActivePassSet := pass.ownerID == n.ID && pass.setName == setName
				if isActivePassSet {
					valName = pass.valName
				}
				targets := set.Values[valName]
				for _, targetID := range slices.Sorted(maps.Keys(targets)) {
					ov := targets[targetID]
					res := out[targetID]
					if res == nil {
						res = &resolvedCheckOverride{
							fieldPaths:   make(map[string][]string),
							activeFields: make(map[string]bool),
						}
						out[targetID] = res
					}
					ovBase := make([]string, 0, len(np)+6)
					ovBase = append(ovBase, np...)
					ovBase = append(ovBase, "states", setName, "values", valName, targetID)
					recordField := func(name string) {
						res.fieldPaths[name] = appendPath(ovBase, name)
						if isActivePassSet {
							res.activeFields[name] = true
						}
					}
					if ov.Visible != nil {
						res.ov.Visible = ov.Visible
						recordField("visible")
					}
					if ov.TextKey != nil {
						res.ov.TextKey = ov.TextKey
						recordField("textKey")
					}
					if ov.TextColor != nil {
						res.ov.TextColor = ov.TextColor
						recordField("textColor")
					}
					if ov.Background != nil {
						res.ov.Background = ov.Background
						recordField("background")
					}
					if ov.Sprite != nil {
						res.ov.Sprite = ov.Sprite
						recordField("sprite")
					}
					if ov.SpriteFrame != nil {
						res.ov.SpriteFrame = ov.SpriteFrame
						recordField("spriteFrame")
					}
					if ov.Offset != nil {
						res.ov.Offset = ov.Offset
						recordField("offset")
					}
					if ov.Width != nil {
						res.ov.Width = ov.Width
						recordField("width")
					}
					if ov.Height != nil {
						res.ov.Height = ov.Height
						recordField("height")
					}
					if ov.Variation != nil {
						res.ov.Variation = ov.Variation
						recordField("variation")
					}
				}
			}
		}
		if len(n.Children) > 0 {
			cp := make([]string, 0, len(np)+1)
			cp = append(cp, np...)
			cp = append(cp, "children")
			walkList(n.Children, cp)
		}
		if n.Child != nil {
			cp := make([]string, 0, len(np)+1)
			cp = append(cp, np...)
			cp = append(cp, "child")
			walkOne(n.Child, cp)
		}
		for ti := range n.Tabs {
			if n.Tabs[ti].Child != nil {
				tp := make([]string, 0, len(np)+3)
				tp = append(tp, np...)
				tp = append(tp, "tabs", strconv.Itoa(ti), "child")
				walkOne(n.Tabs[ti].Child, tp)
			}
		}
	}
	walkList(doc.Nodes, []string{"nodes"})
	return out
}

func flattenScreenNodesForCheck(doc *ScreenDoc, backdrop core.Color, overrides map[string]*resolvedCheckOverride, th *Theme) []flatScreenNode {
	var nodes []flatScreenNode
	var walkOne func(n ScreenNodeDoc, p []string, parentIdx int, parentDC deviceClassFilter, ancBG core.Color, hasAncBG bool, isRoot, parentHidden, insideScroll bool)
	walkList := func(list []ScreenNodeDoc, prefix []string, parentIdx int, parentDC deviceClassFilter, ancBG core.Color, hasAncBG bool, isRoot, parentHidden, insideScroll bool) {
		for i, n := range list {
			p := make([]string, 0, len(prefix)+1)
			p = append(p, prefix...)
			p = append(p, strconv.Itoa(i))
			walkOne(n, p, parentIdx, parentDC, ancBG, hasAncBG, isRoot, parentHidden, insideScroll)
		}
	}
	walkOne = func(n ScreenNodeDoc, p []string, parentIdx int, parentDC deviceClassFilter, ancBG core.Color, hasAncBG bool, isRoot, parentHidden, insideScroll bool) {
		effDoc := n
		hidden := parentHidden
		var ovPaths map[string][]string
		var activeFields map[string]bool
		if res := overrides[n.ID]; res != nil {
			ovPaths = res.fieldPaths
			activeFields = res.activeFields
			if res.ov.Visible != nil && !*res.ov.Visible {
				hidden = true
			}
			if res.ov.TextKey != nil {
				effDoc.TextKey = *res.ov.TextKey
			}
			if res.ov.TextColor != nil {
				effDoc.TextColor = *res.ov.TextColor
			}
			if res.ov.Background != nil {
				effDoc.Background = *res.ov.Background
			}
			if res.ov.Sprite != nil {
				effDoc.Sprite = *res.ov.Sprite
			}
			if res.ov.SpriteFrame != nil {
				effDoc.SpriteFrame = *res.ov.SpriteFrame
			}
			if res.ov.Offset != nil {
				off := *res.ov.Offset
				effDoc.Offset = &off
			}
			if res.ov.Width != nil {
				effDoc.Width = *res.ov.Width
				if effDoc.SizeMode == SizeFitText && *res.ov.Width > 0 {
					effDoc.SizeMode = SizeFixed
				}
			}
			if res.ov.Height != nil {
				effDoc.Height = *res.ov.Height
			}
			if res.ov.Variation != nil {
				effDoc.Variation = *res.ov.Variation
			}
		}

		effDC := intersectDeviceClasses(parentDC, effDoc.DeviceClasses)
		myIdx := len(nodes)
		nodes = append(nodes, flatScreenNode{
			doc:            effDoc,
			path:           p,
			parentIdx:      parentIdx,
			effectiveDC:    effDC,
			inheritedBG:    ancBG,
			hasAncBG:       hasAncBG,
			isRootCanvas:   isRoot,
			insideScroll:   insideScroll,
			hidden:         hidden,
			overridePaths:  ovPaths,
			activeOvFields: activeFields,
		})

		nextBG, nextHasBG := ancBG, hasAncBG
		if effDoc.Background != "" {
			if parsed, err := csscolor.Parse(effDoc.Background); err == nil && parsed != core.Transparent {
				base := backdrop
				if hasAncBG {
					base = ancBG
				}
				if parsed&0xff < 0xff {
					parsed = parsed.Over(base)
				}
				nextBG = parsed
				nextHasBG = true
			}
		} else if effDoc.Backdrop != nil && effDoc.Backdrop.Tint != "" {
			if parsed, err := csscolor.Parse(effDoc.Backdrop.Tint); err == nil && parsed != core.Transparent {
				base := backdrop
				if hasAncBG {
					base = ancBG
				}
				if parsed&0xff < 0xff {
					parsed = parsed.Over(base)
				}
				nextBG = parsed
				nextHasBG = true
			}
		} else if th != nil && screenStyleType(effDoc.Type) == StyleTypePanel && (effDoc.Variation != "" || effDoc.Type == NodeTabs) {
			if box := th.widgetStyle(StyleTypePanel, effDoc.Variation, WidgetState{}).box; box != nil {
				switch {
				case box.Kind == StyleBoxFlat && visibleColor(box.Fill):
					base := backdrop
					if hasAncBG {
						base = ancBG
					}
					fill := box.Fill
					if fill&0xff < 0xff {
						fill = fill.Over(base)
					}
					nextBG = fill
					nextHasBG = true
				case box.Kind == StyleBoxImage || box.Kind == StyleBoxShader:
					nextHasBG = false
				}
			}
		}
		childInsideScroll := insideScroll || effDoc.Type == NodeScroll
		if len(n.Children) > 0 {
			childPrefix := make([]string, 0, len(p)+1)
			childPrefix = append(childPrefix, p...)
			childPrefix = append(childPrefix, "children")
			walkList(n.Children, childPrefix, myIdx, effDC, nextBG, nextHasBG, n.Type == NodeContainer, hidden, childInsideScroll)
		}
		if n.Child != nil {
			cp := make([]string, 0, len(p)+1)
			cp = append(cp, p...)
			cp = append(cp, "child")
			walkOne(*n.Child, cp, myIdx, effDC, nextBG, nextHasBG, false, hidden, childInsideScroll)
		}
		for ti, td := range n.Tabs {
			if td.Child != nil {
				tp := make([]string, 0, len(p)+3)
				tp = append(tp, p...)
				tp = append(tp, "tabs", strconv.Itoa(ti), "child")
				walkOne(*td.Child, tp, myIdx, effDC, nextBG, nextHasBG, false, hidden, childInsideScroll)
			}
		}
	}
	walkList(doc.Nodes, []string{"nodes"}, -1, deviceClassFilter{}, backdrop, false, true, false, false)
	return nodes
}

func screenNodeFieldPath(fn flatScreenNode, field string) []string {
	if p, ok := fn.overridePaths[field]; ok {
		return p
	}
	return appendPath(fn.path, field)
}

func formatCheckNodeContext(nodeID, stateLabel, locale string) string {
	switch {
	case stateLabel != "" && locale != "":
		return fmt.Sprintf("node %q (state %s, locale %q)", nodeID, stateLabel, locale)
	case stateLabel != "":
		return fmt.Sprintf("node %q (state %s)", nodeID, stateLabel)
	case locale != "":
		return fmt.Sprintf("node %q (locale %q)", nodeID, locale)
	default:
		return fmt.Sprintf("node %q", nodeID)
	}
}

// CheckScreen checks doc against the HUD/menu screen quality rules in its default state and in every non-default named node state:
//   - touch areas under 44 pt on phones and tablets;
//   - localized text overflowing its box at any reference device size (landscape Phone 19.5:9 with notch, Tablet 4:3, Desktop 16:9, Ultrawide 21:9, and portrait Phone 9:19.5 with notch and mobile-browser toolbars, filtered by screen orientation);
//   - localization keys, including prompt labels and state overrides, missing from any project locale;
//   - text under 4.5:1 WCAG contrast against its own fill, in a themed button's normal, hover and pressed looks;
//   - variations that opts.Theme does not define, that name a widget type, or that extend another widget type than the node's;
//   - visible nodes whose laid-out bounds extend outside a device viewport's safe area (reported per device);
//   - HUD and menu nodes overlapping desktop hidden title-bar window controls (macOS- and Windows-style).
func CheckScreen(doc *ScreenDoc, opts ScreenCheckOptions) []ScreenIssue {
	if doc == nil {
		return nil
	}
	orientation := doc.EffectiveOrientation()
	if opts.Orientation != "" {
		orientation = opts.Orientation
	}
	devices := opts.Devices
	if len(devices) == 0 {
		switch orientation {
		case ScreenOrientationLandscape:
			devices = ReferenceDevicesFor(doc.DesignWidth, doc.DesignHeight)
		case ScreenOrientationPortrait:
			devices = PortraitReferenceDevicesFor(doc.DesignWidth, doc.DesignHeight)
		default:
			devices = append(
				ReferenceDevicesFor(doc.DesignWidth, doc.DesignHeight),
				PortraitReferenceDevicesFor(doc.DesignWidth, doc.DesignHeight)...,
			)
		}
	}
	backdrop := opts.FallbackBackdrop
	if backdrop == 0 {
		backdrop = core.RGB(0x101216)
	}
	var th Theme
	if opts.Theme != nil {
		th = resolveTheme(opts.Theme)
	} else {
		th = DefaultTheme()
		th.Font.Size = core.Points(DefaultScreenFontSize)
	}
	th.TextScale = clampTextScale(th.TextScale)
	textScales := []float32{th.TextScale}
	if opts.TextScale > 0 {
		if maxScale := clampTextScale(opts.TextScale); maxScale > th.TextScale {
			textScales = append(textScales, maxScale)
		}
	}
	if th.TextMeasurer == nil {
		th.TextMeasurer = screenTextMeasurer
	}

	// Collect sorted unique locales across Locales and Plurals.
	localeSet := make(map[string]bool, len(opts.Locales)+len(opts.Plurals))
	for loc := range opts.Locales {
		localeSet[loc] = true
	}
	for loc := range opts.Plurals {
		localeSet[loc] = true
	}
	locales := slices.Sorted(maps.Keys(localeSet))

	var titleBarDevices []DeviceProfile
	if len(opts.Devices) == 0 {
		if orientation != ScreenOrientationPortrait {
			titleBarDevices = DesktopTitleBarDevicesFor(doc.DesignWidth, doc.DesignHeight)
		}
	} else {
		for _, dev := range opts.Devices {
			if dev.TitleBar.Top > 0 && (dev.TitleBar.Left > 0 || dev.TitleBar.Right > 0) {
				titleBarDevices = append(titleBarDevices, dev)
			}
		}
	}

	passes := []checkStatePass{{}}
	for _, info := range doc.StateSets() {
		for _, val := range info.Values {
			if val == info.Default {
				continue
			}
			passes = append(passes, checkStatePass{
				ownerID: info.NodeID,
				setName: info.Set,
				valName: val,
				label:   info.NodeID + "." + info.Set + "=" + val,
			})
		}
	}

	var issues []ScreenIssue
	defaultIssues := make(map[checkIssueKey]bool)
	defaultMissing := make(map[checkMissingKey]bool)

	for _, pass := range passes {
		isDefault := pass.label == ""
		overrides := resolveCheckStateOverrides(doc, pass)
		nodes := flattenScreenNodesForCheck(doc, backdrop, overrides, &th)
		safeHits := make(map[safeAreaKey][]safeAreaLocaleHit)

		shouldEmit := func(code ScreenIssueCode, fn flatScreenNode, locale string, relevantFields ...string) bool {
			key := checkIssueKey{code: code, nodeID: fn.doc.ID, locale: locale}
			if isDefault {
				defaultIssues[key] = true
				return true
			}
			if !defaultIssues[key] {
				return true
			}
			for _, f := range relevantFields {
				if fn.activeOvFields[f] {
					return true
				}
			}
			return false
		}

		buildInPass := func(buildOpts ScreenBuildOptions) (*BuiltScreen, error) {
			buildOpts.Custom = opts.Custom
			buildOpts.IgnoreUnknownCustom = true
			built, err := BuildScreen(doc, buildOpts)
			if err != nil {
				return nil, err
			}
			if !isDefault {
				if err := built.SetState(pass.ownerID, pass.setName, pass.valName); err != nil {
					return nil, err
				}
			}
			return built, nil
		}

		// 0. Custom node kind check (when Custom registry is supplied).
		if isDefault && opts.Custom != nil {
			for _, fn := range nodes {
				if fn.doc.Type == NodeCustom && opts.Custom[fn.doc.Kind] == nil {
					issues = append(issues, ScreenIssue{
						Code:     IssueUnknownCustomKind,
						NodeID:   fn.doc.ID,
						NodePath: appendPath(fn.path, "kind"),
						Message:  fmt.Sprintf("node %q: unknown custom widget kind %q", fn.doc.ID, fn.doc.Kind),
					})
				}
			}
		}

		// 0b. Variation check (when a Theme is supplied).
		if opts.Theme != nil {
			for _, fn := range nodes {
				n := fn.doc
				if n.Variation == "" {
					continue
				}
				if problem := th.variationProblem(screenStyleType(n.Type), n.Variation); problem != "" && shouldEmit(IssueUnknownVariation, fn, "", "variation") {
					issues = append(issues, ScreenIssue{
						Code:     IssueUnknownVariation,
						NodeID:   n.ID,
						NodePath: screenNodeFieldPath(fn, "variation"),
						State:    pass.label,
						Message:  fmt.Sprintf("%s: %s", formatCheckNodeContext(n.ID, pass.label, ""), problem),
					})
				}
			}
		}

		// 1. Touch area check (< 44 pt on phones and tablets).
		for _, fn := range nodes {
			if fn.hidden {
				continue
			}
			n := fn.doc
			var touchDevices []string
			for _, dev := range devices {
				if dev.Touch && fn.effectiveDC.matches(dev.Class) {
					touchDevices = append(touchDevices, dev.Name)
				}
			}
			if len(touchDevices) == 0 {
				continue
			}
			isTouchWidget := n.Type == NodeTouchButton || n.Type == NodeTouchStick
			isTouchInteractive := (n.Type == NodeButton || n.Type == NodeSlider || n.Type == NodeToggle) && n.TouchHitSize > 0
			if !isTouchWidget && !isTouchInteractive {
				continue
			}
			effectiveHit := n.TouchHitSize
			field := "touchHitSize"
			if effectiveHit <= 0 {
				switch {
				case n.Width > 0 && n.Height > 0:
					effectiveHit = min(n.Width, n.Height)
					field = "width"
					if n.Height < n.Width {
						field = "height"
					}
				case n.Width > 0:
					effectiveHit = n.Width
					field = "width"
				case n.Height > 0:
					effectiveHit = n.Height
					field = "height"
				default:
					field = "id"
				}
			}
			if effectiveHit < MinTouchTargetSize && shouldEmit(IssueTouchAreaTooSmall, fn, "", "width", "height") {
				issues = append(issues, ScreenIssue{
					Code:     IssueTouchAreaTooSmall,
					NodeID:   n.ID,
					NodePath: screenNodeFieldPath(fn, field),
					State:    pass.label,
					Devices:  touchDevices,
					Message:  fmt.Sprintf("%s: touch area is %s pt (minimum %s pt on %s)", formatCheckNodeContext(n.ID, pass.label, ""), formatPoints(effectiveHit), formatPoints(MinTouchTargetSize), strings.Join(touchDevices, ", ")),
				})
			}
		}

		// 2 & 3. Missing text key and localized text overflow across reference sizes.
		if len(locales) > 0 {
			for _, loc := range locales {
				textMap := opts.Locales[loc]
				pluralMap := opts.Plurals[loc]
				expander := newTemplateExpander(opts.Samples, opts.PlaceholderSample, textMap, pluralMap, DefaultScreenFontSize)
				type cachedLookup struct {
					exp expandedTemplate
					ok  bool
				}
				lookupCache := make(map[string]cachedLookup, len(textMap)+len(pluralMap))
				lookup := func(key string) (expandedTemplate, bool) {
					if c, hit := lookupCache[key]; hit {
						return c.exp, c.ok
					}
					var res expandedTemplate
					var ok bool
					if v, found := textMap[key]; found {
						res = expander.expand(key, v)
						ok = true
					} else if pf, found := pluralMap[key]; found {
						res = widestPluralForm(pf, DefaultScreenFontSize, key, expander)
						ok = true
					}
					lookupCache[key] = cachedLookup{exp: res, ok: ok}
					return res, ok
				}

				// Report missing keys for this locale first.
				present := make(map[string]expandedTemplate)
				tabPresent := make(map[string]expandedTemplate)
				for _, fn := range nodes {
					primaryField, primaryKey := fn.doc.localizationKey()
					for _, field := range []struct{ name, key string }{
						{primaryField, primaryKey},
						{"titleKey", fn.doc.TitleKey},
						{"messageKey", fn.doc.MessageKey},
						{"tooltipKey", fn.doc.TooltipKey},
					} {
						if field.key == "" {
							continue
						}
						exp, ok := lookup(field.key)
						if !ok {
							mk := checkMissingKey{nodeID: fn.doc.ID, field: field.name, key: field.key, locale: loc}
							if isDefault {
								defaultMissing[mk] = true
							}
							if isDefault || !defaultMissing[mk] || fn.activeOvFields[field.name] {
								issues = append(issues, ScreenIssue{
									Code:     IssueMissingTextKey,
									NodeID:   fn.doc.ID,
									NodePath: screenNodeFieldPath(fn, field.name),
									Locale:   loc,
									State:    pass.label,
									Message:  fmt.Sprintf("%s: %s %q is missing from locale %q", formatCheckNodeContext(fn.doc.ID, pass.label, loc), field.name, field.key, loc),
								})
							}
						} else if field.name == primaryField {
							present[fn.doc.ID] = exp
						}
					}
					if fn.doc.Type == NodeTabs {
						for ti, td := range fn.doc.Tabs {
							if td.TextKey == "" {
								continue
							}
							exp, ok := lookup(td.TextKey)
							if !ok {
								if isDefault {
									issues = append(issues, ScreenIssue{
										Code:     IssueMissingTextKey,
										NodeID:   fn.doc.ID,
										NodePath: slices.Concat(fn.path, []string{"tabs", strconv.Itoa(ti), "textKey"}),
										Locale:   loc,
										Message:  fmt.Sprintf("node %q (locale %q): tabs[%d].textKey %q is missing from locale %q", fn.doc.ID, loc, ti, td.TextKey, loc),
									})
								}
							} else {
								tabPresent[fn.doc.ID+"#tab#"+strconv.Itoa(ti)] = exp
							}
						}
					}
				}

				// Lay out the screen at every reference device size for this locale to check box and safe-area overflows.
				type overflowRec struct {
					scale        float32
					devices      []string
					maxOver      float32
					boxW         float32
					neededW      float32
					boxH         float32
					neededH      float32
					lines        int
					maxLines     int
					isHeight     bool
					isLineCap    bool
					placeholders []expandedPlaceholder
				}
				overflows := make(map[string]*overflowRec)
				overruns := make(map[string]*overflowRec)

				for scaleIdx, scale := range textScales {
					scaled := th
					scaled.TextScale = scale
					for devIdx, dev := range devices {
						if !isPositiveFinite32(dev.Width) || !isPositiveFinite32(dev.Height) {
							continue
						}
						built, err := buildInPass(ScreenBuildOptions{
							SafeArea:       dev.SafeArea,
							TitleBar:       dev.TitleBar,
							DeviceClass:    dev.Class,
							ViewportWidth:  dev.Width,
							ViewportHeight: dev.Height,
							Text: func(key string) string {
								if exp, ok := lookup(key); ok {
									return exp.text
								}
								return key
							},
							Theme: &scaled,
						})
						if err != nil {
							continue
						}
						built.Layout(core.Bounds{
							Size: core.Size{Width: core.Points(dev.Width), Height: core.Points(dev.Height)},
						})
						if scaleIdx == 0 {
							collectSafeAreaViolations(nodes, built, dev, func(nodeIdx int, over safeAreaOvershoot) {
								k := safeAreaKey{nodeIdx: nodeIdx, devIdx: devIdx}
								safeHits[k] = append(safeHits[k], safeAreaLocaleHit{locale: loc, over: over})
							})
						}
						safeMinX, _, safeMaxX, _, _ := deviceSafeRect(dev)
						safeW := max(float32(0), safeMaxX-safeMinX)

						for _, fn := range nodes {
							if fn.hidden {
								continue
							}
							if fn.doc.Type == NodeTabs && fn.effectiveDC.matches(dev.Class) {
								if tb, ok := built.Widget(fn.doc.ID).(*Tabs); ok && !tb.Hidden {
									padX := 2 * max(th.Padding, 4)
									fontSize := float32(th.Font.Size)
									for ti := range fn.doc.Tabs {
										tabID := fn.doc.ID + "#tab#" + strconv.Itoa(ti)
										exp, ok := tabPresent[tabID]
										if !ok {
											continue
										}
										if rec := overflows[tabID]; rec != nil && rec.scale < scale {
											continue
										}
										btn := tb.TabButton(ti)
										if btn == nil {
											continue
										}
										availW := float32(btn.Bounds().Size.Width)
										if availW <= 0 {
											continue
										}
										tw, _ := MeasureScreenText(exp.text, fontSize*scale)
										neededW := tw + padX
										if over := neededW - availW; over > 0.5 {
											rec := overflows[tabID]
											if rec == nil {
												rec = &overflowRec{
													scale:        scale,
													boxW:         availW,
													neededW:      neededW,
													maxOver:      over,
													placeholders: exp.placeholders,
												}
												overflows[tabID] = rec
											}
											rec.devices = append(rec.devices, dev.Name)
											if over > rec.maxOver {
												rec.maxOver = over
												rec.boxW = availW
												rec.neededW = neededW
											}
										}
									}
								}
							}
							exp, ok := present[fn.doc.ID]
							if !ok || !fn.effectiveDC.matches(dev.Class) {
								continue
							}
							w := built.Widget(fn.doc.ID)
							if w == nil || w.spec().Hidden {
								continue
							}
							fontSize := fn.doc.FontSize
							if fontSize <= 0 {
								fontSize = float32(th.Font.Size)
							}
							nodeFont := th.Font
							nodeFont.Size = core.Points(fontSize * scale)

							var padX, padY float32
							if fn.doc.Padding != nil {
								padX = fn.doc.Padding.Left + fn.doc.Padding.Right
								padY = fn.doc.Padding.Top + fn.doc.Padding.Bottom
							} else if fn.doc.Type == NodeButton && fn.doc.Width == 0 {
								padX = 2 * max(th.Padding, 4)
								padY = max(th.Padding, 4)
							} else if fn.doc.Type == NodeButton {
								padY = max(th.Padding, 4)
							} else if fn.doc.Type == NodeTextField {
								padL, padR, _, _ := resolveTextFieldPadding(core.Edges{}, &th)
								padX = padL + padR
							} else if fn.doc.Type == NodeToggle {
								boxSize := max(fontSize*scale*1.15, 18)
								indicatorW := boxSize
								if st, ok := ParseToggleStyle(fn.doc.Style); ok && st == ToggleSwitch {
									indicatorW = boxSize * 1.8
								}
								pad := max(th.Padding*0.5, 4)
								gap := max(th.Padding*0.75, 8)
								padX = indicatorW + 2*pad + gap
							} else if fn.doc.Type == NodeSlider {
								const minSliderTrack float32 = 48
								gap := max(th.Padding*0.75, 8)
								padX = 4 + gap + minSliderTrack
							} else if fn.doc.Type == NodeProgressBar {
								padX = 8
							}
							boxW := float32(w.Bounds().Size.Width)

							var availW float32
							if fn.doc.SizeMode == SizeFitText {
								availW = safeW
								if !fn.doc.KeepInSafeArea() {
									availW = dev.Width
								}
							} else if boxW > 0 {
								availW = boxW
							} else if fn.doc.Width > 0 {
								availW = fn.doc.Width
							}
							if availW <= 0 {
								continue
							}

							nodeWrap := resolveWidgetWrap(parseScreenWrap(fn.doc.Wrap))
							nodeOverrun := parseScreenOverrun(fn.doc.Overrun)
							nodeMaxLines := fn.doc.MaxLines

							record := func(target map[string]*overflowRec, over float32, recVal overflowRec) {
								if prev := target[fn.doc.ID]; prev != nil && prev.scale < scale {
									return
								}
								rec := target[fn.doc.ID]
								if rec == nil {
									r := recVal
									r.scale = scale
									r.maxOver = over
									r.placeholders = exp.placeholders
									target[fn.doc.ID] = &r
									rec = &r
								}
								rec.devices = append(rec.devices, dev.Name)
								if over > rec.maxOver {
									rec.maxOver = over
									rec.boxW = recVal.boxW
									rec.neededW = recVal.neededW
									rec.boxH = recVal.boxH
									rec.neededH = recVal.neededH
									rec.lines = recVal.lines
									rec.maxLines = recVal.maxLines
									rec.isHeight = recVal.isHeight
									rec.isLineCap = recVal.isLineCap
								}
							}

							if nodeWrap != text.WrapNone || (nodeMaxLines > 0 && strings.ContainsAny(exp.text, "\r\n")) {
								contentW := max(0, availW-padX)
								measureLine := func(line string) float32 {
									mw, _ := th.TextMeasurer(line, nodeFont)
									return mw
								}
								_, lineH := th.TextMeasurer("Mg", nodeFont)
								if lineH <= 0 {
									lineH = fontSize * scale * 1.25
								}
								allRes := text.LayoutLines(exp.text, text.LineLayoutOptions{
									MaxWidth: contentW,
									Wrap:     nodeWrap,
									Ellipsis: "…",
								}, measureLine)
								exceedsWidth := allRes.MaxLineWidth > contentW+0.5
								exceedsLines := nodeMaxLines > 0 && len(allRes.Lines) > nodeMaxLines
								visLines := len(allRes.Lines)
								if visLines == 0 {
									visLines = 1
								}
								if nodeMaxLines > 0 && visLines > nodeMaxLines {
									visLines = nodeMaxLines
								}
								neededH := float32(float32(visLines)*lineH) + padY
								exceedsHeight := fn.doc.Height > 0 && neededH > fn.doc.Height+0.5

								if !exceedsWidth && !exceedsLines && !exceedsHeight {
									continue
								}
								if nodeOverrun != text.OverrunNone && !exceedsHeight {
									overVal := float32(len(allRes.Lines) - nodeMaxLines)
									isLineCap := exceedsLines
									if !exceedsLines {
										overVal = allRes.MaxLineWidth - contentW
									}
									record(overruns, overVal, overflowRec{
										boxW:      availW,
										neededW:   allRes.MaxLineWidth + padX,
										lines:     len(allRes.Lines),
										maxLines:  nodeMaxLines,
										isLineCap: isLineCap,
									})
								} else if exceedsHeight {
									record(overflows, neededH-fn.doc.Height, overflowRec{
										boxW:     availW,
										boxH:     fn.doc.Height,
										neededH:  neededH,
										lines:    visLines,
										isHeight: true,
									})
								} else if exceedsLines {
									record(overflows, float32(len(allRes.Lines)-nodeMaxLines), overflowRec{
										boxW:      availW,
										lines:     len(allRes.Lines),
										maxLines:  nodeMaxLines,
										isLineCap: true,
									})
								} else {
									record(overflows, allRes.MaxLineWidth-contentW, overflowRec{
										boxW:    availW,
										neededW: allRes.MaxLineWidth + padX,
									})
								}
								continue
							}

							tw, _ := th.TextMeasurer(exp.text, nodeFont)
							if fn.doc.Type == NodePrompt && opts.PromptFallback != nil {
								tw += measurePromptFallback(opts.PromptFallback(fn.doc.Action), fontSize*scale)
							}
							neededW := tw + padX
							if over := neededW - availW; over > 0.5 {
								recVal := overflowRec{
									boxW:    availW,
									neededW: neededW,
								}
								if nodeOverrun != text.OverrunNone {
									record(overruns, over, recVal)
								} else {
									record(overflows, over, recVal)
								}
							}
						}
					}
				}

				for _, fn := range nodes {
					if fn.doc.Type == NodeTabs {
						for ti, td := range fn.doc.Tabs {
							tabID := fn.doc.ID + "#tab#" + strconv.Itoa(ti)
							rec := overflows[tabID]
							if rec == nil {
								continue
							}
							key := checkIssueKey{code: IssueTextOverflow, nodeID: tabID, locale: loc}
							if isDefault {
								defaultIssues[key] = true
							} else if defaultIssues[key] && !fn.activeOvFields["width"] {
								continue
							}
							var atScale string
							if rec.scale != 1 {
								atScale = fmt.Sprintf(" at text scale %d%%", int(math.Round(float64(rec.scale)*100)))
							}
							var phDetail string
							if len(rec.placeholders) > 0 {
								phDetail = "; " + formatExpandedPlaceholders(rec.placeholders)
							}
							issues = append(issues, ScreenIssue{
								Code:     IssueTextOverflow,
								Severity: SeverityError,
								NodeID:   fn.doc.ID,
								NodePath: slices.Concat(fn.path, []string{"tabs", strconv.Itoa(ti), "textKey"}),
								Locale:   loc,
								State:    pass.label,
								Devices:  rec.devices,
								Message: fmt.Sprintf(
									"%s: text for key %q overflows %s pt box by %s pt%s (needs %s pt%s; %s)",
									formatCheckNodeContext(fn.doc.ID, pass.label, loc), td.TextKey,
									formatPoints(rec.boxW), formatPoints(rec.maxOver), atScale, formatPoints(rec.neededW), phDetail,
									strings.Join(rec.devices, ", "),
								),
							})
						}
					}
					if rec := overflows[fn.doc.ID]; rec != nil && shouldEmit(IssueTextOverflow, fn, loc, "textKey", "width", "height") {
						field, key := fn.doc.localizationKey()
						if rec.isHeight && fn.activeOvFields["height"] {
							field = "height"
						} else if fn.activeOvFields["textKey"] {
							field = "textKey"
						} else if fn.activeOvFields["width"] {
							field = "width"
						} else if fn.activeOvFields["height"] {
							field = "height"
						} else if rec.isHeight && fn.doc.Height > 0 {
							field = "height"
						} else if rec.isLineCap && fn.doc.MaxLines > 0 {
							field = "maxLines"
						} else if fn.doc.SizeMode != SizeFitText && fn.doc.Width > 0 {
							field = "width"
						}
						var atScale string
						if rec.scale != 1 {
							atScale = fmt.Sprintf(" at text scale %d%%", int(math.Round(float64(rec.scale)*100)))
						}
						var phDetail string
						if len(rec.placeholders) > 0 {
							phDetail = "; " + formatExpandedPlaceholders(rec.placeholders)
						}
						ctx := formatCheckNodeContext(fn.doc.ID, pass.label, loc)
						var msg string
						switch {
						case rec.isHeight:
							msg = fmt.Sprintf(
								"%s: wrapped text for key %q overflows %s pt height by %s pt%s (needs %s pt across %d lines%s; %s)",
								ctx, key,
								formatPoints(rec.boxH), formatPoints(rec.maxOver), atScale, formatPoints(rec.neededH), rec.lines, phDetail,
								strings.Join(rec.devices, ", "),
							)
						case rec.isLineCap:
							msg = fmt.Sprintf(
								"%s: wrapped text for key %q overflows maxLines %d (needs %d lines in %s pt box%s%s; %s)",
								ctx, key,
								rec.maxLines, rec.lines, formatPoints(rec.boxW), atScale, phDetail,
								strings.Join(rec.devices, ", "),
							)
						default:
							msg = fmt.Sprintf(
								"%s: text for key %q overflows %s pt box by %s pt%s (needs %s pt%s; %s)",
								ctx, key,
								formatPoints(rec.boxW), formatPoints(rec.maxOver), atScale, formatPoints(rec.neededW), phDetail,
								strings.Join(rec.devices, ", "),
							)
						}
						issues = append(issues, ScreenIssue{
							Code:     IssueTextOverflow,
							Severity: SeverityError,
							NodeID:   fn.doc.ID,
							NodePath: screenNodeFieldPath(fn, field),
							Locale:   loc,
							State:    pass.label,
							Devices:  rec.devices,
							Message:  msg,
						})
					}
					if rec := overruns[fn.doc.ID]; rec != nil && shouldEmit(IssueTextOverrun, fn, loc, "textKey", "width", "height") {
						_, key := fn.doc.localizationKey()
						var atScale string
						if rec.scale != 1 {
							atScale = fmt.Sprintf(" at text scale %d%%", int(math.Round(float64(rec.scale)*100)))
						}
						var phDetail string
						if len(rec.placeholders) > 0 {
							phDetail = "; " + formatExpandedPlaceholders(rec.placeholders)
						}
						ctx := formatCheckNodeContext(fn.doc.ID, pass.label, loc)
						var msg string
						if rec.isLineCap {
							msg = fmt.Sprintf(
								"%s: text for key %q is cut by overrun %q after %d lines (needs %d lines in %s pt box%s%s; %s)",
								ctx, key, fn.doc.Overrun,
								rec.maxLines, rec.lines, formatPoints(rec.boxW), atScale, phDetail,
								strings.Join(rec.devices, ", "),
							)
						} else {
							msg = fmt.Sprintf(
								"%s: text for key %q is cut by overrun %q in %s pt box by %s pt%s (needs %s pt%s; %s)",
								ctx, key, fn.doc.Overrun,
								formatPoints(rec.boxW), formatPoints(rec.maxOver), atScale, formatPoints(rec.neededW), phDetail,
								strings.Join(rec.devices, ", "),
							)
						}
						issues = append(issues, ScreenIssue{
							Code:     IssueTextOverrun,
							Severity: SeverityWarning,
							NodeID:   fn.doc.ID,
							NodePath: screenNodeFieldPath(fn, "overrun"),
							Locale:   loc,
							State:    pass.label,
							Devices:  rec.devices,
							Message:  msg,
						})
					}
				}
			}
		}

		// 4. Text contrast check (< 4.5:1 against its outline when outlined, otherwise against its fill).
		for _, fn := range nodes {
			if fn.hidden {
				continue
			}
			n := fn.doc
			if _, key := n.localizationKey(); key == "" && n.Type != NodePrompt && n.Type != NodeActionBar {
				continue
			}
			// When an outline is set on the node or inherited from the theme, contrast
			// is measured against the effective outline color surrounding the glyphs.
			nodeFX := text.TextEffects{Outline: n.Outline}
			if n.OutlineColor != "" {
				if parsed, err := csscolor.Parse(n.OutlineColor); err == nil {
					nodeFX.OutlineColor = core.SetColor(parsed)
				}
			}
			effFX := resolveTextEffects(nodeFX, th.TextEffects)
			outlineColor := effFX.OutlineColor
			hasOutline := effFX.Outline > 0 && outlineColor&0xff != 0

			base := backdrop
			if fn.hasAncBG {
				base = fn.inheritedBG
			}
			styleType := screenStyleType(n.Type)
			// Interactive controls drawn with theme styles are checked in each look they show text in; disabled text is exempt, as WCAG exempts inactive controls.
			states := []WidgetState{{}}
			if len(th.Styles) > 0 {
				switch n.Type {
				case NodeButton, NodeToggle, NodeSlider:
					states = append(states, WidgetState{Hovered: true}, WidgetState{Pressed: true})
				case NodeTextField:
					states = append(states, WidgetState{Hovered: true})
				}
			}
			for _, state := range states {
				var style resolvedStyle
				if styleType != "" {
					style = th.widgetStyle(styleType, n.Variation, state)
				}
				var bg core.Color
				hasBG := false
				fromStyle := false
				// Interactive controls fill hover and pressed looks with theme colors over their own background, as Button.draw, Toggle.draw and Slider.draw do.
				stateFill := (n.Type == NodeButton || n.Type == NodeToggle || n.Type == NodeSlider) && (state.Hovered || state.Pressed)
				if n.Background != "" && !stateFill {
					if parsed, err := csscolor.Parse(n.Background); err == nil && parsed != core.Transparent {
						if parsed&0xff < 0xff {
							parsed = parsed.Over(base)
						}
						bg = parsed
						hasBG = true
					}
				} else if n.Background == "" && style.box != nil {
					// An image box's colors are unknown; a line box, or a flat one without a fill, shows the fill behind it.
					switch {
					case style.box.Kind == StyleBoxFlat && visibleColor(style.box.Fill):
						bg = style.box.Fill
						if bg&0xff < 0xff {
							bg = bg.Over(base)
						}
						hasBG, fromStyle = true, true
					case style.box.Kind != StyleBoxImage && style.box.Kind != StyleBoxShader && fn.hasAncBG:
						bg, hasBG = fn.inheritedBG, true
					}
				} else if stateFill || n.Type == NodeButton {
					switch {
					case state.Pressed:
						bg = th.Active
					case state.Hovered:
						bg = th.Hover
					default:
						bg = th.Background
					}
					hasBG = true
				} else if n.Type == NodeTextField || n.Type == NodeProgressBar {
					bg = th.Track
					hasBG = true
				} else if fn.hasAncBG {
					bg = fn.inheritedBG
					hasBG = true
				}

				var contrastBG core.Color
				against := "fill"
				if hasOutline {
					against = "outline"
					if outlineColor&0xff < 0xff {
						over := backdrop
						if hasBG {
							over = bg
						}
						contrastBG = outlineColor.Over(over)
					} else {
						contrastBG = outlineColor
					}
				} else {
					if !hasBG {
						continue
					}
					contrastBG = bg
				}
				switch {
				case state.Pressed:
					against = "pressed " + against
				case state.Hovered:
					against = "hover " + against
				}

				fg := th.Text
				if style.textColor != 0 {
					fg = style.textColor
					fromStyle = true
				}
				if n.TextColor != "" {
					if parsed, err := csscolor.Parse(n.TextColor); err == nil {
						fg = parsed
					}
				}
				ratio := a11y.ContrastRatio(fg, contrastBG)
				if ratio >= MinTextContrastRatio {
					continue
				}
				if shouldEmit(IssueLowContrast, fn, "", "textColor", "background", "variation") {
					field := "id"
					switch {
					case fn.activeOvFields["textColor"]:
						field = "textColor"
					case fn.activeOvFields["background"]:
						field = "background"
					case fn.activeOvFields["variation"]:
						field = "variation"
					case n.TextColor != "":
						field = "textColor"
					case hasOutline && n.OutlineColor != "":
						field = "outlineColor"
					case n.Background != "":
						field = "background"
					case fromStyle && n.Variation != "":
						field = "variation"
					}
					issues = append(issues, ScreenIssue{
						Code:     IssueLowContrast,
						NodeID:   n.ID,
						NodePath: screenNodeFieldPath(fn, field),
						State:    pass.label,
						Message:  fmt.Sprintf("%s: text contrast %.2f:1 against %s is under the %.1f:1 minimum", formatCheckNodeContext(n.ID, pass.label, ""), ratio, against, MinTextContrastRatio),
					})
				}
				break
			}
		}

		// 5. Safe-area bounds check (visible nodes extending outside the viewport's safe area, reported per device).
		if len(locales) == 0 {
			for devIdx, dev := range devices {
				if !isPositiveFinite32(dev.Width) || !isPositiveFinite32(dev.Height) {
					continue
				}
				built, err := buildInPass(ScreenBuildOptions{
					SafeArea:       dev.SafeArea,
					TitleBar:       dev.TitleBar,
					DeviceClass:    dev.Class,
					ViewportWidth:  dev.Width,
					ViewportHeight: dev.Height,
					Theme:          &th,
				})
				if err != nil {
					continue
				}
				built.Layout(core.Bounds{
					Size: core.Size{Width: core.Points(dev.Width), Height: core.Points(dev.Height)},
				})
				collectSafeAreaViolations(nodes, built, dev, func(nodeIdx int, over safeAreaOvershoot) {
					k := safeAreaKey{nodeIdx: nodeIdx, devIdx: devIdx}
					safeHits[k] = append(safeHits[k], safeAreaLocaleHit{over: over})
				})
			}
		}
		for nodeIdx, fn := range nodes {
			if fn.hidden {
				continue
			}
			for devIdx, dev := range devices {
				hits := safeHits[safeAreaKey{nodeIdx: nodeIdx, devIdx: devIdx}]
				if len(hits) == 0 {
					continue
				}
				if len(locales) == 0 || len(hits) == len(locales) {
					if !shouldEmit(IssueOutsideSafeArea, fn, dev.Name, "visible", "offset", "width", "height", "textKey", "sprite", "spriteFrame") {
						continue
					}
					var worst safeAreaOvershoot
					for _, h := range hits {
						worst.left = max(worst.left, h.over.left)
						worst.right = max(worst.right, h.over.right)
						worst.top = max(worst.top, h.over.top)
						worst.bottom = max(worst.bottom, h.over.bottom)
					}
					issues = append(issues, makeOutsideSafeAreaIssue(fn, dev.Name, "", pass.label, worst))
				} else {
					for _, h := range hits {
						if !shouldEmit(IssueOutsideSafeArea, fn, dev.Name+"\x00"+h.locale, "visible", "offset", "width", "height", "textKey", "sprite", "spriteFrame") {
							continue
						}
						issues = append(issues, makeOutsideSafeAreaIssue(fn, dev.Name, h.locale, pass.label, h.over))
					}
				}
			}
		}

		// 6. Desktop hidden title-bar window-control overlap check (macOS- and Windows-style controls).
		if len(titleBarDevices) > 0 {
			overlapDevices := make(map[string][]string)
			for _, dev := range titleBarDevices {
				if !isPositiveFinite32(dev.Width) || !isPositiveFinite32(dev.Height) {
					continue
				}
				controls := titleBarControlRects(dev.Width, dev.TitleBar)
				if len(controls) == 0 {
					continue
				}
				built, err := buildInPass(ScreenBuildOptions{
					SafeArea:       dev.SafeArea,
					TitleBar:       dev.TitleBar,
					DeviceClass:    dev.Class,
					ViewportWidth:  dev.Width,
					ViewportHeight: dev.Height,
					Theme:          &th,
				})
				if err != nil {
					continue
				}
				built.Layout(core.Bounds{
					Size: core.Size{Width: core.Points(dev.Width), Height: core.Points(dev.Height)},
				})
				for _, fn := range nodes {
					if fn.hidden || !fn.isRootCanvas || !fn.effectiveDC.matches(dev.Class) {
						continue
					}
					if fn.doc.Type == NodeContainer || fn.doc.Type == NodeControllerReconnect {
						continue
					}
					if fn.doc.Anchor == AnchorFill && !fn.doc.KeepInSafeArea() {
						continue
					}
					w := built.Widget(fn.doc.ID)
					if w == nil || w.spec().Hidden {
						continue
					}
					b := w.Bounds()
					if b.Size.Width <= 0 || b.Size.Height <= 0 {
						continue
					}
					for _, ctrl := range controls {
						if boundsOverlap(b, ctrl) {
							overlapDevices[fn.doc.ID] = append(overlapDevices[fn.doc.ID], dev.Name)
							break
						}
					}
				}
			}
			for _, fn := range nodes {
				devs := overlapDevices[fn.doc.ID]
				if len(devs) == 0 {
					continue
				}
				if !shouldEmit(IssueTitleBarOverlap, fn, "", "offset", "width", "height") {
					continue
				}
				field := "id"
				switch {
				case fn.activeOvFields["offset"]:
					field = "offset"
				case fn.doc.SafeArea != nil && !*fn.doc.SafeArea:
					field = "safeArea"
				case fn.doc.Offset != nil:
					field = "offset"
				case fn.doc.Anchor != "":
					field = "anchor"
				}
				issues = append(issues, ScreenIssue{
					Code:     IssueTitleBarOverlap,
					NodeID:   fn.doc.ID,
					NodePath: screenNodeFieldPath(fn, field),
					State:    pass.label,
					Devices:  devs,
					Message:  fmt.Sprintf("%s: overlaps desktop window controls (%s)", formatCheckNodeContext(fn.doc.ID, pass.label, ""), strings.Join(devs, ", ")),
				})
			}
		}
	}

	return issues
}

type safeAreaOvershoot struct {
	left, right, top, bottom float32
}

func (o safeAreaOvershoot) max() float32 {
	return max(max(o.left, o.right), max(o.top, o.bottom))
}

type safeAreaKey struct {
	nodeIdx int
	devIdx  int
}

type safeAreaLocaleHit struct {
	locale string
	over   safeAreaOvershoot
}

func deviceSafeRect(dev DeviceProfile) (minX, minY, maxX, maxY float32, ok bool) {
	if !isPositiveFinite32(dev.Width) || !isPositiveFinite32(dev.Height) {
		return 0, 0, 0, 0, false
	}
	l := clampSafeInset(dev.SafeArea.Left)
	r := clampSafeInset(dev.SafeArea.Right)
	t := clampSafeInset(dev.SafeArea.Top)
	b := clampSafeInset(dev.SafeArea.Bottom)
	minX = min(l, dev.Width)
	maxX = max(minX, dev.Width-r)
	minY = min(t, dev.Height)
	maxY = max(minY, dev.Height-b)
	return minX, minY, maxX, maxY, true
}

func collectSafeAreaViolations(nodes []flatScreenNode, built *BuiltScreen, dev DeviceProfile, report func(nodeIdx int, over safeAreaOvershoot)) {
	safeMinX, safeMinY, safeMaxX, safeMaxY, ok := deviceSafeRect(dev)
	if !ok || built == nil {
		return
	}
	flagged := make([]bool, len(nodes))
	for idx, fn := range nodes {
		if fn.parentIdx >= 0 && flagged[fn.parentIdx] {
			flagged[idx] = true
			continue
		}
		if fn.hidden {
			continue
		}
		if !fn.effectiveDC.matches(dev.Class) {
			continue
		}
		if fn.doc.Type == NodeControllerReconnect || isPassThroughContainer(fn.doc) || fn.insideScroll {
			continue
		}
		if fn.doc.Anchor == AnchorFill && !fn.doc.KeepInSafeArea() {
			continue
		}
		w := built.Widget(fn.doc.ID)
		if w == nil || w.spec().Hidden {
			continue
		}
		b := w.Bounds()
		x := float32(b.Origin.X)
		y := float32(b.Origin.Y)
		bw := float32(b.Size.Width)
		bh := float32(b.Size.Height)
		if !isFinite32(x) || !isFinite32(y) || !isPositiveFinite32(bw) || !isPositiveFinite32(bh) {
			continue
		}
		over := safeAreaOvershoot{
			left:   max(float32(0), safeMinX-x),
			right:  max(float32(0), (x+bw)-safeMaxX),
			top:    max(float32(0), safeMinY-y),
			bottom: max(float32(0), (y+bh)-safeMaxY),
		}
		if over.max() <= safeAreaOverflowEpsilon {
			continue
		}
		flagged[idx] = true
		report(idx, over)
	}
}

func makeOutsideSafeAreaIssue(fn flatScreenNode, devName, locale, stateLabel string, over safeAreaOvershoot) ScreenIssue {
	var edges []string
	if over.left > safeAreaOverflowEpsilon {
		edges = append(edges, fmt.Sprintf("left by %s pt", formatPoints(over.left)))
	}
	if over.right > safeAreaOverflowEpsilon {
		edges = append(edges, fmt.Sprintf("right by %s pt", formatPoints(over.right)))
	}
	if over.top > safeAreaOverflowEpsilon {
		edges = append(edges, fmt.Sprintf("top by %s pt", formatPoints(over.top)))
	}
	if over.bottom > safeAreaOverflowEpsilon {
		edges = append(edges, fmt.Sprintf("bottom by %s pt", formatPoints(over.bottom)))
	}
	field := "id"
	switch {
	case fn.activeOvFields["offset"]:
		field = "offset"
	case fn.activeOvFields["width"] && (over.left > safeAreaOverflowEpsilon || over.right > safeAreaOverflowEpsilon):
		field = "width"
	case fn.activeOvFields["height"] && (over.top > safeAreaOverflowEpsilon || over.bottom > safeAreaOverflowEpsilon):
		field = "height"
	case fn.doc.SafeArea != nil && !*fn.doc.SafeArea:
		field = "safeArea"
	case (over.left > safeAreaOverflowEpsilon || over.right > safeAreaOverflowEpsilon) && fn.doc.Width > 0:
		field = "width"
	case (over.top > safeAreaOverflowEpsilon || over.bottom > safeAreaOverflowEpsilon) && fn.doc.Height > 0:
		field = "height"
	case fn.doc.Offset != nil:
		field = "offset"
	case fn.doc.Anchor != "":
		field = "anchor"
	}
	var prefix string
	switch {
	case stateLabel != "" && locale != "":
		prefix = fmt.Sprintf("node %q (state %s, locale %q, %s)", fn.doc.ID, stateLabel, locale, devName)
	case stateLabel != "":
		prefix = fmt.Sprintf("node %q (state %s, %s)", fn.doc.ID, stateLabel, devName)
	case locale != "":
		prefix = fmt.Sprintf("node %q (locale %q, %s)", fn.doc.ID, locale, devName)
	default:
		prefix = fmt.Sprintf("node %q (%s)", fn.doc.ID, devName)
	}
	return ScreenIssue{
		Code:     IssueOutsideSafeArea,
		NodeID:   fn.doc.ID,
		NodePath: screenNodeFieldPath(fn, field),
		Locale:   locale,
		State:    stateLabel,
		Devices:  []string{devName},
		Message:  fmt.Sprintf("%s: extends outside safe area (%s)", prefix, strings.Join(edges, ", ")),
	}
}

func titleBarControlRects(width float32, tb core.Edges) []core.Bounds {
	if tb.Top <= 0 {
		return nil
	}
	var rects []core.Bounds
	if tb.Left > 0 {
		rects = append(rects, core.Bounds{
			Origin: core.Point{X: 0, Y: 0},
			Size:   core.Size{Width: tb.Left, Height: tb.Top},
		})
	}
	if tb.Right > 0 {
		x := max(core.Points(0), core.Points(width)-tb.Right)
		rects = append(rects, core.Bounds{
			Origin: core.Point{X: x, Y: 0},
			Size:   core.Size{Width: tb.Right, Height: tb.Top},
		})
	}
	return rects
}

func boundsOverlap(a, b core.Bounds) bool {
	return a.Origin.X < b.Origin.X+b.Size.Width &&
		a.Origin.X+a.Size.Width > b.Origin.X &&
		a.Origin.Y < b.Origin.Y+b.Size.Height &&
		a.Origin.Y+a.Size.Height > b.Origin.Y
}

func measurePromptFallback(prefix string, fontSize float32) float32 {
	if prefix == "" {
		return 0
	}
	width, _ := MeasureScreenText(prefix, fontSize)
	return width
}

func widestPluralForm(pf l10n.PluralForms, fontSize float32, key string, exp *templateExpander) expandedTemplate {
	if exp == nil {
		exp = newTemplateExpander(nil, "", nil, nil, fontSize)
	}
	return exp.expandPluralForms(key, pf)
}

func appendPath(base []string, extra string) []string {
	out := make([]string, 0, len(base)+1)
	out = append(out, base...)
	out = append(out, extra)
	return out
}

func formatPoints(v float32) string {
	rounded := math.Round(float64(v)*10) / 10
	if rounded == math.Trunc(rounded) {
		return strconv.Itoa(int(rounded))
	}
	return strconv.FormatFloat(rounded, 'f', 1, 64)
}
