package text

import (
	"bytes"
	"image"
	imagedraw "image/draw"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	maxRichTagDepth   = 64
	defaultWaveAmp    = float32(3)
	defaultWaveFreq   = float32(4)
	defaultWaveSpeed  = float32(6)
	defaultShakeAmp   = float32(2)
	defaultShakeSpeed = float32(30)
	fauxItalicShear   = float32(0.22)
	maxTintCacheSize  = 256
)

// RichStyle holds the active visual attributes of a parsed rich text token.
type RichStyle struct {
	// Color is the token's foreground color; 0 means inherit the default color.
	Color core.Color
	// Scale multiplies the base text scale; 0 means 1.
	Scale float32
	// Bold requests bold rendering (BoldFont/BoldItalicFont, faux-bold, or
	// core.FontWeightBold on platform text).
	Bold bool
	// Italic requests italic rendering (ItalicFont/BoldItalicFont, faux-italic
	// skew, or core.Font.Italic on platform text).
	Italic bool
	// Effect configures a deterministic per-glyph animation effect.
	Effect GlyphEffect
	// Effects configures outline, drop shadow, underline, and strikethrough for this token.
	Effects TextEffects
}

func (s RichStyle) effectiveScale() float32 {
	if s.Scale <= 0 {
		return 1
	}
	return s.Scale
}

// RichTokenKind distinguishes text glyphs, inline icons, and typewriter pauses.
type RichTokenKind uint8

const (
	// TokenGlyph is a single Unicode rune with an active RichStyle.
	TokenGlyph RichTokenKind = iota
	// TokenIcon is an inline icon ([icon=name ...]) with an active RichStyle.
	TokenIcon
	// TokenPause is a zero-width typewriter pause ([pause=seconds]).
	TokenPause
)

// RichToken is one parsed unit in a RichText document.
type RichToken struct {
	Kind RichTokenKind
	// Rune is set when Kind == TokenGlyph.
	Rune rune
	// IconName is set when Kind == TokenIcon.
	IconName string
	// IconWidth and IconHeight override the resolved icon's intrinsic dimensions when > 0.
	IconWidth, IconHeight float32
	// PauseSeconds is the pause duration in seconds when Kind == TokenPause.
	PauseSeconds float32
	// Style holds the color, scale, bold, italic, and effect active on this token.
	Style RichStyle
}

// RichRun groups contiguous glyphs sharing identical style into a string, or
// represents a single inline icon or pause token.
type RichRun struct {
	Kind RichTokenKind
	// Text holds the run's runes when Kind == TokenGlyph.
	Text string
	// IconName, IconWidth, IconHeight are set when Kind == TokenIcon.
	IconName              string
	IconWidth, IconHeight float32
	// PauseSeconds is set when Kind == TokenPause.
	PauseSeconds float32
	// Style is the shared RichStyle for this run.
	Style RichStyle
}

// RichText is a parsed rich text document consisting of styled tokens.
type RichText struct {
	Tokens []RichToken
	// Links holds the [link=id]...[/link] spans in source order, with rune offsets into PlainText.
	Links []RichLink
}

// Empty reports whether rt has no tokens.
func (rt RichText) Empty() bool {
	return len(rt.Tokens) == 0
}

// PlainText returns all text runes in rt with markup tags, icons, and pauses removed.
func (rt RichText) PlainText() string {
	var b strings.Builder
	for _, tok := range rt.Tokens {
		if tok.Kind == TokenGlyph {
			b.WriteRune(tok.Rune)
		}
	}
	return b.String()
}

// Runs groups contiguous glyph tokens with matching style into string runs,
// preserving inline icons and pauses in order.
func (rt RichText) Runs() []RichRun {
	if len(rt.Tokens) == 0 {
		return nil
	}
	var runs []RichRun
	var textBuf strings.Builder
	var curStyle RichStyle
	inText := false

	flushText := func() {
		if !inText {
			return
		}
		runs = append(runs, RichRun{
			Kind:  TokenGlyph,
			Text:  textBuf.String(),
			Style: curStyle,
		})
		textBuf.Reset()
		inText = false
	}

	for _, tok := range rt.Tokens {
		if tok.Kind == TokenGlyph {
			if inText && richStylesEqual(curStyle, tok.Style) {
				textBuf.WriteRune(tok.Rune)
			} else {
				flushText()
				curStyle = tok.Style
				textBuf.WriteRune(tok.Rune)
				inText = true
			}
			continue
		}
		flushText()
		runs = append(runs, RichRun{
			Kind:         tok.Kind,
			IconName:     tok.IconName,
			IconWidth:    tok.IconWidth,
			IconHeight:   tok.IconHeight,
			PauseSeconds: tok.PauseSeconds,
			Style:        tok.Style,
		})
	}
	flushText()
	return runs
}

func richStylesEqual(a, b RichStyle) bool {
	return a.Color == b.Color &&
		a.Scale == b.Scale &&
		a.Bold == b.Bold &&
		a.Italic == b.Italic &&
		a.Effects == b.Effects &&
		a.Effect.Kind == b.Effect.Kind &&
		a.Effect.Seed == b.Effect.Seed &&
		a.Effect.Amplitude == b.Effect.Amplitude &&
		a.Effect.Frequency == b.Effect.Frequency &&
		a.Effect.Speed == b.Effect.Speed &&
		a.Effect.Custom == nil && b.Effect.Custom == nil
}

// Icon describes an inline image or sprite atlas frame embedded inside rich text.
type Icon struct {
	// Image is the texture containing the icon. When empty and Atlas != nil,
	// Atlas.Image is used.
	Image core.ImageSource
	// Atlas optionally identifies the sprite.Atlas holding Frame for sprite.Batch grouping.
	Atlas *sprite.Atlas
	// Frame is the sub-rectangle in Image/Atlas. When Frame.W == 0 && Frame.H == 0,
	// the entire Image is drawn.
	Frame sprite.Frame
	// Width and Height are the icon's drawn size in points at scale 1.
	// When 0, they default to Frame.Width/Frame.Height (or Frame.W/Frame.H, or Image size).
	Width, Height float32
	// Advance is the horizontal cursor advance in points at scale 1.
	// When <= 0, it defaults to Width.
	Advance float32
	// BaselineOffset shifts the icon vertically relative to the text baseline
	// (positive moves down, negative moves up). With 0, the bottom of the icon
	// sits on the text baseline.
	BaselineOffset float32
}

// IconResolver resolves an inline icon name (from [icon=name]) to an Icon.
type IconResolver func(name string) (Icon, bool)

// AtlasIconResolver returns an IconResolver that looks up named frames in atlas.
func AtlasIconResolver(atlas *sprite.Atlas) IconResolver {
	return func(name string) (Icon, bool) {
		if atlas == nil {
			return Icon{}, false
		}
		frame, ok := atlas.Frames[name]
		if !ok {
			return Icon{}, false
		}
		w, h := frame.Width, frame.Height
		if w <= 0 {
			w = frame.W
		}
		if h <= 0 {
			h = frame.H
		}
		return Icon{
			Image:  atlas.Image,
			Atlas:  atlas,
			Frame:  frame,
			Width:  w,
			Height: h,
		}, true
	}
}

// RichOptions configures layout and rendering of RichText.
//
// Its zero value draws all tokens left-aligned at scale 1 and full opacity
// with no wrapping.
type RichOptions struct {
	// Options holds MaxWidth, Align, Scale, Alpha, LineSpacing, and Z.
	Options
	// Color is the default foreground color when a token has no [color=...] tag.
	// Zero means untinted for bitmap fonts, or the drawing's current fill color
	// for platform text.
	Color core.Color
	// Icons resolves [icon=name] tags. When nil or unresolved, icons are skipped.
	Icons IconResolver
	// BoldFont, ItalicFont, and BoldItalicFont are optional alternate bitmap fonts
	// used for [b], [i], and [b][i] spans. When nil, faux-bold or faux-italic
	// rendering is applied using the base font.
	BoldFont       *Font
	ItalicFont     *Font
	BoldItalicFont *Font
	// Elapsed is the animation time in seconds used when evaluating per-glyph
	// effects ([wave], [shake], or EffectCustom).
	Elapsed float32
	// Platform optionally supplies platform text rendering settings when drawing
	// via DrawRich with a nil bitmap Font.
	Platform *PlatformStyle
	// Direction selects the base direction for rich layout and logical alignment (AlignStart, AlignEnd). DirectionAuto resolves each paragraph's base direction from its first strong character.
	Direction RichDirection
}

// RichDirection controls bidirectional ordering in rich layout.
type RichDirection uint8

const (
	DirectionAuto RichDirection = iota
	DirectionLTR
	DirectionRTL
)

// RichPlacement is one laid-out visible glyph or inline icon in a RichLayout.
// Positions are relative to the layout's origin (0, 0).
type RichPlacement struct {
	// Index is the zero-based revealable unit index used by Typewriter and
	// EvalGlyphTransform.
	Index int
	// Kind is TokenGlyph or TokenIcon.
	Kind RichTokenKind
	// Rune is the first character of Text when Kind == TokenGlyph.
	Rune rune
	// Text is what the placement draws when Kind == TokenGlyph. A platform layout, which the platform shapes, places a whole grapheme cluster in logical order (a letter with its marks, an emoji sequence); a bitmap layout, which draws one glyph per rune, places a single rune, so a cluster of several runes has several placements sharing one Index, at a right-to-left level a paired bracket is already mirrored, and an Arabic letter is the presentation form for how it joins its neighbors when the font has it, with a lam-alef ligature placed at the lam and nothing at the alef.
	Text string
	// Glyph is the bitmap glyph metrics when laid out with a bitmap Font.
	Glyph Glyph
	// Font is the resolved bitmap font for this glyph (base or Bold/Italic variant).
	Font *Font
	// Icon is the resolved inline icon when Kind == TokenIcon.
	Icon Icon
	// Style is the active RichStyle on this placement.
	Style RichStyle
	// Scale is the combined scale (baseScale * tokenScale).
	Scale float32
	// X and Y are the top-left position of the drawn glyph/icon rectangle, in points.
	X, Y float32
	// W and H are the drawn width and height of the glyph/icon rectangle, in points.
	W, H float32
	// BaselineY is the Y coordinate of this placement's line baseline, in points.
	BaselineY float32
	// Line is the zero-based line index containing this placement.
	Line int
	// FauxBold is true when Bold is active without a dedicated BoldFont/BoldItalicFont.
	FauxBold bool
	// FauxItalic is true when Italic is active without a dedicated ItalicFont/BoldItalicFont.
	FauxItalic bool
	// PlatformFont is set when laid out via LayoutRichPlatform.
	PlatformFont core.Font
	// isPlatform marks placements laid out for platform text rendering.
	isPlatform bool
}

// RichLine summarizes one wrapped line of a RichLayout.
type RichLine struct {
	// Index is the zero-based line index.
	Index int
	// X is the aligned starting X offset of the line relative to origin.
	X float32
	// Y is the top Y coordinate of the line relative to origin.
	Y float32
	// Width is the measured advance width of the line in points.
	Width float32
	// Height is the total line height in points.
	Height float32
	// Baseline is the distance from Y down to the line's baseline in points.
	Baseline float32
}

// RichLayout is the laid-out geometry of a RichText.
type RichLayout struct {
	// Size is the overall bounding width and height of the laid-out rich text.
	Size core.Size
	// Lines holds per-line metrics and alignment offsets.
	Lines []RichLine
	// Placements holds every visible glyph and inline icon in reading order.
	Placements []RichPlacement
	// TotalUnits is the total number of revealable units (non-newline glyphs + icons).
	TotalUnits int
	// isPlatform records whether this layout was produced by LayoutRichPlatform.
	isPlatform bool
	// platformBaselineYShift records the Y adjustment for platform text baseline mode.
	platformColor   core.Color
	platformAlpha   float32
	platformEffects TextEffects
	// platformRuns holds the runs the platform shapes, in visual order line by line.
	platformRuns []*platformRun
}

// --- Markup Parser ---

type richTagKind uint8

const (
	richTagNone richTagKind = iota
	richTagColor
	richTagScale
	richTagSize
	richTagBold
	richTagItalic
	richTagWave
	richTagShake
	richTagIcon
	richTagPause
	richTagLink
	richTagOutline
	richTagShadow
	richTagUnderline
	richTagStrike
)

type richParseNodeKind uint8

const (
	parseNodeText richParseNodeKind = iota
	parseNodeIcon
	parseNodePause
	parseNodeTag
)

type richParseNode struct {
	kind     richParseNodeKind
	rawOpen  string
	text     string
	tagKind  richTagKind
	color    core.Color
	scale    float32
	effect   GlyphEffect
	effects  TextEffects
	iconName string
	iconW    float32
	iconH    float32
	pauseSec float32
	linkID   string
	children []richParseNode
	closed   bool
}

// ParseRich parses forgiving inline rich text markup into a RichText.
//
// Supported tags:
//   - [color=#RRGGBB] / [color=#RRGGBBAA] / [color=gold] ... [/color]
//   - [scale=1.25] ... [/scale], [size=1.25] ... [/size]
//   - [b] ... [/b], [i] ... [/i], [u] ... [/u], [s] ... [/s]
//   - [outline=2 color=#000] ... [/outline]
//   - [shadow=1,1 color=#0008] ... [/shadow] (optional blur=N)
//   - [icon=coin] or [icon=coin w=16 h=16]
//   - [wave amp=3 freq=4 speed=6] ... [/wave]
//   - [shake amp=2 speed=30] ... [/shake]
//   - [pause=0.2]
//   - [link=codex.burn] ... [/link]
//   - [[ escapes a literal '['
//
// A link tag adds no text: its span is recorded in RichText.Links with rune offsets into PlainText, the same spans ParseRichLinks returns. Links cannot be nested, so a link that contains another link is dropped together with the inner link, while the text of both stays.
//
// Any invalid, unknown, malformed, mismatched, or unclosed markup never errors
// or panics and falls back cleanly to plain text.
func ParseRich(src string) RichText {
	if src == "" {
		return RichText{}
	}
	if strings.IndexByte(src, '[') < 0 {
		// Fast path: plain text with no markup tags avoids building an intermediate parse tree.
		n := utf8.RuneCountInString(src)
		tokens := make([]RichToken, n)
		if n == len(src) {
			for i := 0; i < len(src); i++ {
				tokens[i] = RichToken{Kind: TokenGlyph, Rune: rune(src[i])}
			}
		} else {
			idx := 0
			for _, r := range src {
				tokens[idx] = RichToken{Kind: TokenGlyph, Rune: r}
				idx++
			}
		}
		return RichText{Tokens: tokens}
	}

	root := &richParseNode{kind: parseNodeTag, closed: true}
	stack := []*richParseNode{root}

	appendText := func(s string) {
		if s == "" {
			return
		}
		top := stack[len(stack)-1]
		top.children = append(top.children, richParseNode{kind: parseNodeText, text: s})
	}

	i := 0
	for i < len(src) {
		if src[i] != '[' {
			next := strings.IndexByte(src[i:], '[')
			if next < 0 {
				appendText(src[i:])
				break
			}
			appendText(src[i : i+next])
			i += next
			continue
		}

		// Escaped literal bracket: "[[" -> "["
		if i+1 < len(src) && src[i+1] == '[' {
			appendText("[")
			i += 2
			continue
		}

		// Find matching ']' before any newline or nested '['.
		closeIdx := -1
		for j := i + 1; j < len(src); j++ {
			ch := src[j]
			if ch == ']' {
				closeIdx = j
				break
			}
			if ch == '[' || ch == '\n' || ch == '\r' {
				break
			}
		}
		if closeIdx < 0 {
			appendText("[")
			i++
			continue
		}

		rawTag := src[i : closeIdx+1]
		inner := strings.TrimSpace(src[i+1 : closeIdx])
		if inner == "" {
			appendText(rawTag)
			i = closeIdx + 1
			continue
		}

		if inner[0] == '/' {
			closeKind, ok := parseClosingTag(strings.TrimSpace(inner[1:]))
			if ok && len(stack) > 1 && stack[len(stack)-1].tagKind == closeKind {
				done := stack[len(stack)-1]
				done.closed = true
				stack = stack[:len(stack)-1]
				parent := stack[len(stack)-1]
				parent.children = append(parent.children, *done)
				i = closeIdx + 1
				continue
			}
			appendText(rawTag)
			i = closeIdx + 1
			continue
		}

		node, selfClosing, ok := parseOpeningTag(inner, rawTag)
		if !ok {
			appendText(rawTag)
			i = closeIdx + 1
			continue
		}
		if selfClosing {
			top := stack[len(stack)-1]
			top.children = append(top.children, node)
			i = closeIdx + 1
			continue
		}
		if len(stack)-1 >= maxRichTagDepth {
			appendText(rawTag)
			i = closeIdx + 1
			continue
		}
		nodeCopy := node
		stack = append(stack, &nodeCopy)
		i = closeIdx + 1
	}

	// Unwind any unclosed tags; they remain closed=false and fall back to plain text.
	for len(stack) > 1 {
		unclosed := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		parent := stack[len(stack)-1]
		parent.children = append(parent.children, *unclosed)
	}

	var e richEmitter
	e.emit(root.children, RichStyle{Scale: 1})
	return RichText{Tokens: e.tokens, Links: e.links}
}

// richEmitter flattens the parse tree into tokens and records link spans as rune offsets into the glyph tokens, which are exactly the runes of PlainText.
type richEmitter struct {
	tokens []RichToken
	links  []RichLink
	glyphs int
	// dropLinks is non-zero inside a link that contains another link, whose spans are all dropped.
	dropLinks int
}

func (e *richEmitter) glyph(r rune, style RichStyle) {
	e.tokens = append(e.tokens, RichToken{Kind: TokenGlyph, Rune: r, Style: style})
	e.glyphs++
}

func (e *richEmitter) emit(nodes []richParseNode, style RichStyle) {
	for _, n := range nodes {
		switch n.kind {
		case parseNodeText:
			for _, r := range n.text {
				e.glyph(r, style)
			}
		case parseNodeIcon:
			e.tokens = append(e.tokens, RichToken{
				Kind:       TokenIcon,
				IconName:   n.iconName,
				IconWidth:  n.iconW,
				IconHeight: n.iconH,
				Style:      style,
			})
		case parseNodePause:
			e.tokens = append(e.tokens, RichToken{
				Kind:         TokenPause,
				PauseSeconds: n.pauseSec,
				Style:        style,
			})
		case parseNodeTag:
			if !n.closed {
				for _, r := range n.rawOpen {
					e.glyph(r, style)
				}
				e.emit(n.children, style)
				continue
			}
			childStyle := style
			switch n.tagKind {
			case richTagColor:
				childStyle.Color = n.color
			case richTagScale, richTagSize:
				childStyle.Scale = style.effectiveScale() * n.scale
			case richTagBold:
				childStyle.Bold = true
			case richTagItalic:
				childStyle.Italic = true
			case richTagWave, richTagShake:
				childStyle.Effect = n.effect
			case richTagOutline:
				childStyle.Effects.Outline = n.effects.Outline
				childStyle.Effects.OutlineColor = n.effects.OutlineColor
			case richTagShadow:
				childStyle.Effects.Shadow = n.effects.Shadow
				childStyle.Effects.ShadowColor = n.effects.ShadowColor
				childStyle.Effects.ShadowBlur = n.effects.ShadowBlur
			case richTagUnderline:
				childStyle.Effects.Underline = true
			case richTagStrike:
				childStyle.Effects.Strike = true
			case richTagLink:
				e.emitLink(n, childStyle)
				continue
			}
			e.emit(n.children, childStyle)
		}
	}
}

func (e *richEmitter) emitLink(n richParseNode, style RichStyle) {
	if e.dropLinks > 0 || richNodesHaveLink(n.children) {
		e.dropLinks++
		e.emit(n.children, style)
		e.dropLinks--
		return
	}
	start := e.glyphs
	e.emit(n.children, style)
	e.links = append(e.links, RichLink{ID: n.linkID, Start: start, End: e.glyphs})
}

// richNodesHaveLink reports whether nodes hold a closed link at any depth. Children of a closed tag are always closed, because a closing tag only matches the innermost open tag.
func richNodesHaveLink(nodes []richParseNode) bool {
	for _, n := range nodes {
		if n.kind != parseNodeTag {
			continue
		}
		if n.closed && n.tagKind == richTagLink {
			return true
		}
		if richNodesHaveLink(n.children) {
			return true
		}
	}
	return false
}

func parseClosingTag(name string) (richTagKind, bool) {
	switch strings.ToLower(name) {
	case "color":
		return richTagColor, true
	case "scale":
		return richTagScale, true
	case "size":
		return richTagSize, true
	case "b":
		return richTagBold, true
	case "i":
		return richTagItalic, true
	case "wave":
		return richTagWave, true
	case "shake":
		return richTagShake, true
	case "link":
		return richTagLink, true
	case "outline":
		return richTagOutline, true
	case "shadow":
		return richTagShadow, true
	case "u":
		return richTagUnderline, true
	case "s":
		return richTagStrike, true
	default:
		return richTagNone, false
	}
}

func parseOpeningTag(inner, rawTag string) (node richParseNode, selfClosing bool, ok bool) {
	if strings.HasPrefix(strings.ToLower(inner), "link=") {
		id := inner[len("link="):]
		if id == "" || strings.ContainsAny(id, "[]\r\n") {
			return richParseNode{}, false, false
		}
		return richParseNode{kind: parseNodeTag, rawOpen: rawTag, tagKind: richTagLink, linkID: id}, false, true
	}
	fields := strings.Fields(inner)
	if len(fields) == 0 {
		return richParseNode{}, false, false
	}

	head := fields[0]
	rest := fields[1:]
	tagName, primaryVal, hasPrimary := strings.Cut(head, "=")
	tagName = strings.ToLower(tagName)

	switch tagName {
	case "b":
		if hasPrimary || len(rest) > 0 {
			return richParseNode{}, false, false
		}
		return richParseNode{kind: parseNodeTag, rawOpen: rawTag, tagKind: richTagBold}, false, true

	case "i":
		if hasPrimary || len(rest) > 0 {
			return richParseNode{}, false, false
		}
		return richParseNode{kind: parseNodeTag, rawOpen: rawTag, tagKind: richTagItalic}, false, true

	case "u":
		if hasPrimary || len(rest) > 0 {
			return richParseNode{}, false, false
		}
		return richParseNode{kind: parseNodeTag, rawOpen: rawTag, tagKind: richTagUnderline}, false, true

	case "s":
		if hasPrimary || len(rest) > 0 {
			return richParseNode{}, false, false
		}
		return richParseNode{kind: parseNodeTag, rawOpen: rawTag, tagKind: richTagStrike}, false, true

	case "outline":
		if !hasPrimary || primaryVal == "" {
			return richParseNode{}, false, false
		}
		w, valid := parsePositiveFloat32(primaryVal)
		if !valid {
			return richParseNode{}, false, false
		}
		col := core.RGB(0x000000)
		seenColor := false
		for _, attr := range rest {
			k, v, eq := strings.Cut(attr, "=")
			if !eq || v == "" {
				return richParseNode{}, false, false
			}
			switch strings.ToLower(k) {
			case "color":
				if seenColor {
					return richParseNode{}, false, false
				}
				c, ok := parseRichColor(v)
				if !ok {
					return richParseNode{}, false, false
				}
				col = c
				seenColor = true
			default:
				return richParseNode{}, false, false
			}
		}
		return richParseNode{
			kind:    parseNodeTag,
			rawOpen: rawTag,
			tagKind: richTagOutline,
			effects: TextEffects{Outline: w, OutlineColor: col},
		}, false, true

	case "shadow":
		if !hasPrimary || primaryVal == "" {
			return richParseNode{}, false, false
		}
		dxStr, dyStr, hasComma := strings.Cut(primaryVal, ",")
		if !hasComma || dxStr == "" || dyStr == "" || strings.Contains(dyStr, ",") {
			return richParseNode{}, false, false
		}
		dx, okX := parseFiniteFloat32(dxStr)
		dy, okY := parseFiniteFloat32(dyStr)
		if !okX || !okY {
			return richParseNode{}, false, false
		}
		col := core.RGBA(0x000000, 0.5)
		var blur float32
		seenColor, seenBlur := false, false
		for _, attr := range rest {
			k, v, eq := strings.Cut(attr, "=")
			if !eq || v == "" {
				return richParseNode{}, false, false
			}
			switch strings.ToLower(k) {
			case "color":
				if seenColor {
					return richParseNode{}, false, false
				}
				c, ok := parseRichColor(v)
				if !ok {
					return richParseNode{}, false, false
				}
				col = c
				seenColor = true
			case "blur":
				if seenBlur {
					return richParseNode{}, false, false
				}
				bv, ok := parseNonNegativeFloat32(v)
				if !ok {
					return richParseNode{}, false, false
				}
				blur = bv
				seenBlur = true
			default:
				return richParseNode{}, false, false
			}
		}
		if dx == 0 && dy == 0 && blur == 0 {
			return richParseNode{}, false, false
		}
		return richParseNode{
			kind:    parseNodeTag,
			rawOpen: rawTag,
			tagKind: richTagShadow,
			effects: TextEffects{
				Shadow:      core.Point{X: core.Points(dx), Y: core.Points(dy)},
				ShadowColor: col,
				ShadowBlur:  blur,
			},
		}, false, true

	case "color":
		if !hasPrimary || primaryVal == "" || len(rest) > 0 {
			return richParseNode{}, false, false
		}
		col, valid := parseRichColor(primaryVal)
		if !valid {
			return richParseNode{}, false, false
		}
		return richParseNode{kind: parseNodeTag, rawOpen: rawTag, tagKind: richTagColor, color: col}, false, true

	case "scale", "size":
		if !hasPrimary || primaryVal == "" || len(rest) > 0 {
			return richParseNode{}, false, false
		}
		v, valid := parsePositiveFloat32(primaryVal)
		if !valid {
			return richParseNode{}, false, false
		}
		kind := richTagScale
		if tagName == "size" {
			kind = richTagSize
		}
		return richParseNode{kind: parseNodeTag, rawOpen: rawTag, tagKind: kind, scale: v}, false, true

	case "icon":
		if !hasPrimary || primaryVal == "" {
			return richParseNode{}, false, false
		}
		var w, h float32
		for _, attr := range rest {
			k, v, eq := strings.Cut(attr, "=")
			if !eq || v == "" {
				return richParseNode{}, false, false
			}
			switch strings.ToLower(k) {
			case "w", "width":
				fv, valid := parsePositiveFloat32(v)
				if !valid {
					return richParseNode{}, false, false
				}
				w = fv
			case "h", "height":
				fv, valid := parsePositiveFloat32(v)
				if !valid {
					return richParseNode{}, false, false
				}
				h = fv
			default:
				return richParseNode{}, false, false
			}
		}
		return richParseNode{
			kind:     parseNodeIcon,
			rawOpen:  rawTag,
			tagKind:  richTagIcon,
			iconName: primaryVal,
			iconW:    w,
			iconH:    h,
		}, true, true

	case "pause":
		if !hasPrimary || primaryVal == "" || len(rest) > 0 {
			return richParseNode{}, false, false
		}
		v, valid := parseNonNegativeFloat32(primaryVal)
		if !valid {
			return richParseNode{}, false, false
		}
		return richParseNode{
			kind:     parseNodePause,
			rawOpen:  rawTag,
			tagKind:  richTagPause,
			pauseSec: v,
		}, true, true

	case "wave":
		if hasPrimary {
			return richParseNode{}, false, false
		}
		eff := GlyphEffect{
			Kind:      EffectWave,
			Amplitude: defaultWaveAmp,
			Frequency: defaultWaveFreq,
			Speed:     defaultWaveSpeed,
		}
		for _, attr := range rest {
			k, v, eq := strings.Cut(attr, "=")
			if !eq || v == "" {
				return richParseNode{}, false, false
			}
			switch strings.ToLower(k) {
			case "amp", "amplitude":
				fv, valid := parseFiniteFloat32(v)
				if !valid {
					return richParseNode{}, false, false
				}
				eff.Amplitude = fv
			case "freq", "frequency":
				fv, valid := parseFiniteFloat32(v)
				if !valid {
					return richParseNode{}, false, false
				}
				eff.Frequency = fv
			case "speed":
				fv, valid := parseFiniteFloat32(v)
				if !valid {
					return richParseNode{}, false, false
				}
				eff.Speed = fv
			case "seed":
				sv, err := strconv.ParseUint(v, 10, 64)
				if err != nil {
					return richParseNode{}, false, false
				}
				eff.Seed = sv
			default:
				return richParseNode{}, false, false
			}
		}
		return richParseNode{kind: parseNodeTag, rawOpen: rawTag, tagKind: richTagWave, effect: eff}, false, true

	case "shake":
		if hasPrimary {
			return richParseNode{}, false, false
		}
		eff := GlyphEffect{
			Kind:      EffectShake,
			Amplitude: defaultShakeAmp,
			Speed:     defaultShakeSpeed,
		}
		for _, attr := range rest {
			k, v, eq := strings.Cut(attr, "=")
			if !eq || v == "" {
				return richParseNode{}, false, false
			}
			switch strings.ToLower(k) {
			case "amp", "amplitude":
				fv, valid := parseFiniteFloat32(v)
				if !valid {
					return richParseNode{}, false, false
				}
				eff.Amplitude = fv
			case "speed":
				fv, valid := parseFiniteFloat32(v)
				if !valid {
					return richParseNode{}, false, false
				}
				eff.Speed = fv
			case "freq", "frequency":
				fv, valid := parseFiniteFloat32(v)
				if !valid {
					return richParseNode{}, false, false
				}
				eff.Frequency = fv
			case "seed":
				sv, err := strconv.ParseUint(v, 10, 64)
				if err != nil {
					return richParseNode{}, false, false
				}
				eff.Seed = sv
			default:
				return richParseNode{}, false, false
			}
		}
		return richParseNode{kind: parseNodeTag, rawOpen: rawTag, tagKind: richTagShake, effect: eff}, false, true

	default:
		return richParseNode{}, false, false
	}
}

func parseFiniteFloat32(s string) (float32, bool) {
	v, err := strconv.ParseFloat(s, 32)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return float32(v), true
}

func parsePositiveFloat32(s string) (float32, bool) {
	v, ok := parseFiniteFloat32(s)
	if !ok || v <= 0 {
		return 0, false
	}
	return v, true
}

func parseNonNegativeFloat32(s string) (float32, bool) {
	v, ok := parseFiniteFloat32(s)
	if !ok || v < 0 {
		return 0, false
	}
	return v, true
}

var namedRichColors = map[string]core.Color{
	"black":   core.RGB(0x000000),
	"white":   core.RGB(0xffffff),
	"red":     core.RGB(0xff0000),
	"green":   core.RGB(0x008000),
	"lime":    core.RGB(0x00ff00),
	"blue":    core.RGB(0x0000ff),
	"yellow":  core.RGB(0xffff00),
	"gold":    core.RGB(0xffd700),
	"orange":  core.RGB(0xffa500),
	"cyan":    core.RGB(0x00ffff),
	"aqua":    core.RGB(0x00ffff),
	"magenta": core.RGB(0xff00ff),
	"purple":  core.RGB(0x800080),
	"pink":    core.RGB(0xffc0cb),
	"gray":    core.RGB(0x808080),
	"grey":    core.RGB(0x808080),
	"silver":  core.RGB(0xc0c0c0),
	"brown":   core.RGB(0xa52a2a),
}

func parseRichColor(s string) (core.Color, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	if c, err := core.ParseColor(s); err == nil && c != 0 {
		return c, true
	}
	if c, ok := namedRichColors[strings.ToLower(s)]; ok {
		return c, true
	}
	if strings.HasPrefix(s, "#") {
		return parseHexColor(s[1:])
	}
	return 0, false
}

func parseHexColor(hex string) (core.Color, bool) {
	switch len(hex) {
	case 3:
		r, ok1 := parseHexNibble(hex[0])
		g, ok2 := parseHexNibble(hex[1])
		b, ok3 := parseHexNibble(hex[2])
		if !ok1 || !ok2 || !ok3 {
			return 0, false
		}
		return packColor(r*17, g*17, b*17, 255), true
	case 4:
		r, ok1 := parseHexNibble(hex[0])
		g, ok2 := parseHexNibble(hex[1])
		b, ok3 := parseHexNibble(hex[2])
		a, ok4 := parseHexNibble(hex[3])
		if !ok1 || !ok2 || !ok3 || !ok4 {
			return 0, false
		}
		return packColor(r*17, g*17, b*17, a*17), true
	case 6:
		v, err := strconv.ParseUint(hex, 16, 32)
		if err != nil {
			return 0, false
		}
		return core.RGB(uint32(v)), true
	case 8:
		v, err := strconv.ParseUint(hex, 16, 32)
		if err != nil {
			return 0, false
		}
		c := core.Color(v)
		if c == 0 {
			return core.Transparent, true
		}
		return c, true
	default:
		return 0, false
	}
}

func parseHexNibble(ch byte) (uint32, bool) {
	switch {
	case ch >= '0' && ch <= '9':
		return uint32(ch - '0'), true
	case ch >= 'a' && ch <= 'f':
		return uint32(ch-'a') + 10, true
	case ch >= 'A' && ch <= 'F':
		return uint32(ch-'A') + 10, true
	default:
		return 0, false
	}
}

func packColor(r, g, b, a uint32) core.Color {
	c := core.Color((r << 24) | (g << 16) | (b << 8) | a)
	if c == 0 {
		return core.Transparent
	}
	return c
}

// --- Rich Layout & Wrapping ---

type indexedRichToken struct {
	token      RichToken
	index      int  // revealable unit index (-1 for newlines)
	isEllipsis bool // keeps synthetic ellipsis tokens separate from the last text cluster in RTL reordering
	ligated    bool // an alef that the lam before it draws as a lam-alef ligature in a bitmap layout; it draws nothing
}

func indexRichTokens(rt RichText) (items []indexedRichToken, totalUnits int) {
	items = make([]indexedRichToken, 0, len(rt.Tokens))
	for i := 0; i < len(rt.Tokens); i++ {
		tok := rt.Tokens[i]
		if tok.Kind == TokenPause {
			continue
		}
		if tok.Kind == TokenGlyph {
			if tok.Rune == '\r' {
				if i+1 < len(rt.Tokens) && rt.Tokens[i+1].Kind == TokenGlyph && rt.Tokens[i+1].Rune == '\n' {
					continue
				}
				tok.Rune = '\n'
			}
			if tok.Rune == '\n' {
				items = append(items, indexedRichToken{token: tok, index: -1})
				continue
			}
		}
		items = append(items, indexedRichToken{token: tok, index: -1})
	}
	assignGraphemeIndices(items, &totalUnits)
	return items, totalUnits
}

func assignGraphemeIndices(items []indexedRichToken, totalUnits *int) {
	for i := 0; i < len(items); {
		if items[i].token.Kind == TokenIcon {
			items[i].index = *totalUnits
			*totalUnits = *totalUnits + 1
			i++
			continue
		}
		if items[i].token.Kind != TokenGlyph || items[i].token.Rune == '\n' {
			i++
			continue
		}
		start := i
		var b strings.Builder
		for i < len(items) && items[i].token.Kind == TokenGlyph && items[i].token.Rune != '\n' {
			b.WriteRune(items[i].token.Rune)
			i++
		}
		clusters := GraphemeClusters(b.String())
		for _, cluster := range clusters {
			n := utf8.RuneCountInString(cluster)
			for j := 0; j < n && start < i; j++ {
				items[start].index = *totalUnits
				start++
			}
			*totalUnits = *totalUnits + 1
		}
	}
}

// reorderRichLine puts one wrapped line of tokens in visual order under its paragraph's resolved base direction. The bidirectional levels come from l10n.VisualRuneOrder over the line's runes (an inline icon counts as U+FFFC, a neutral), so each token keeps its own style and reveal index even when the line repeats a letter, and a paired bracket at a right-to-left level draws mirrored as VisualOrder does. Tokens of one grapheme cluster stay together in logical order.
func reorderRichLine(line []indexedRichToken, base l10n.Direction) []indexedRichToken {
	if len(line) < 2 {
		return line
	}
	runes := make([]rune, len(line))
	for i, it := range line {
		runes[i] = it.token.Rune
		if it.token.Kind != TokenGlyph {
			runes[i] = '\uFFFC'
		}
	}
	logical := string(runes)
	order := l10n.VisualRuneOrder(logical, base)
	visual := []rune(l10n.VisualOrder(logical, base))
	if len(order) != len(line) || len(visual) != len(line) {
		return line
	}
	drawn := make([]rune, len(line)) // rune drawn for each logical token, after mirroring
	for p, i := range order {
		drawn[i] = visual[p]
	}
	emitted := make([]bool, len(line))
	ordered := make([]indexedRichToken, 0, len(line))
	for _, i := range order {
		if emitted[i] {
			continue
		}
		start, end := i, i+1
		if idx := line[i].index; idx >= 0 {
			isEll := line[i].isEllipsis
			for start > 0 && line[start-1].index == idx && line[start-1].isEllipsis == isEll {
				start--
			}
			for end < len(line) && line[end].index == idx && line[end].isEllipsis == isEll {
				end++
			}
		}
		for k := start; k < end; k++ {
			emitted[k] = true
			it := line[k]
			if it.token.Kind == TokenGlyph {
				it.token.Rune = drawn[k]
			}
			ordered = append(ordered, it)
		}
	}
	return ordered
}

func splitRichParagraphs(items []indexedRichToken) [][]indexedRichToken {
	if len(items) == 0 {
		return nil
	}
	var paras [][]indexedRichToken
	start := 0
	for i, it := range items {
		if it.token.Kind == TokenGlyph && it.token.Rune == '\n' {
			paras = append(paras, items[start:i])
			start = i + 1
		}
	}
	paras = append(paras, items[start:])
	return paras
}

func isRichSpace(tok RichToken) bool {
	return tok.Kind == TokenGlyph && (tok.Rune == ' ' || tok.Rune == '\t')
}

func isRichSoftHyphen(tok RichToken) bool {
	return tok.Kind == TokenGlyph && tok.Rune == '\u00AD'
}

func trimRightRichSpace(seq []indexedRichToken) []indexedRichToken {
	end := len(seq)
	for end > 0 && isRichSpace(seq[end-1].token) {
		end--
	}
	return seq[:end]
}

func visibleRichLine(seq []indexedRichToken, softBreak bool) []indexedRichToken {
	trimmed := trimRightRichSpace(seq)
	hasSHY := false
	for _, it := range trimmed {
		if isRichSoftHyphen(it.token) {
			hasSHY = true
			break
		}
	}
	if !hasSHY {
		return trimmed
	}
	out := make([]indexedRichToken, 0, len(trimmed))
	lastIdx := len(trimmed) - 1
	for i, it := range trimmed {
		if isRichSoftHyphen(it.token) {
			if softBreak && i == lastIdx {
				it.token.Rune = '-'
				out = append(out, it)
			}
			continue
		}
		out = append(out, it)
	}
	return out
}

func richRunes(seq []indexedRichToken) []rune {
	runes := make([]rune, len(seq))
	for i, it := range seq {
		if it.token.Kind == TokenGlyph {
			runes[i] = it.token.Rune
		} else {
			runes[i] = '\uFFFC'
		}
	}
	return runes
}

// groupRichClusters splits seq into slices where each slice is one extended grapheme cluster
// (tokens sharing the same revealable unit index) or a single unindexed token.
func groupRichClusters(seq []indexedRichToken) [][]indexedRichToken {
	var clusters [][]indexedRichToken
	for i := 0; i < len(seq); {
		start := i
		idx := seq[i].index
		i++
		if idx >= 0 {
			isEll := seq[start].isEllipsis
			for i < len(seq) && seq[i].index == idx && seq[i].isEllipsis == isEll {
				i++
			}
		}
		clusters = append(clusters, seq[start:i])
	}
	return clusters
}

func makeRichEllipsisTokens(template []indexedRichToken, ellipsis string) []indexedRichToken {
	var style RichStyle
	idx := 0
	if len(template) > 0 {
		last := template[len(template)-1]
		style = last.token.Style
		if last.index >= 0 {
			idx = last.index
		}
	}
	runes := []rune(ellipsis)
	out := make([]indexedRichToken, len(runes))
	for i, r := range runes {
		out[i] = indexedRichToken{
			token: RichToken{
				Kind:  TokenGlyph,
				Rune:  r,
				Style: style,
			},
			index:      idx,
			isEllipsis: true,
		}
	}
	return out
}

type wrappedRichLine struct {
	tokens  []indexedRichToken
	autoDir l10n.Direction
}

func layoutRichLines(items []indexedRichToken, opts LineLayoutOptions, measure func([]indexedRichToken) float32) []wrappedRichLine {
	if len(items) == 0 {
		return nil
	}
	if !finite32(opts.MaxWidth) || opts.MaxWidth < 0 {
		opts.MaxWidth = 0
	}
	ellipsis := opts.Ellipsis
	if ellipsis == "" {
		ellipsis = "…"
	}
	paragraphs := splitRichParagraphs(items)

	effectiveWrap := opts.Wrap
	if effectiveWrap == WrapDefault {
		if opts.MaxWidth > 0 {
			effectiveWrap = WrapWordSmart
		} else {
			effectiveWrap = WrapNone
		}
	}

	var lines []wrappedRichLine
	for _, para := range paragraphs {
		paraDir := l10n.TextDirection(string(richRunes(para)))
		if len(para) == 0 {
			lines = append(lines, wrappedRichLine{autoDir: paraDir})
			continue
		}
		if opts.MaxWidth <= 0 || effectiveWrap == WrapNone {
			lines = append(lines, wrappedRichLine{tokens: visibleRichLine(para, false), autoDir: paraDir})
			continue
		}
		var wrapped [][]indexedRichToken
		if effectiveWrap == WrapArbitrary {
			wrapped = wrapRichArbitrary(para, opts.MaxWidth, measure)
		} else {
			wrapped = wrapRichParagraphUAX14(para, opts.MaxWidth, effectiveWrap, opts.LineBreak, measure)
		}
		for _, ln := range wrapped {
			lines = append(lines, wrappedRichLine{tokens: ln, autoDir: paraDir})
		}
	}

	hadMoreLines := false
	if opts.MaxLines > 0 && len(lines) > opts.MaxLines {
		lines = lines[:opts.MaxLines]
		hadMoreLines = true
	}

	if opts.Overrun != OverrunNone {
		if hadMoreLines && (opts.Overrun == OverrunEllipsis || opts.Overrun == OverrunWordEllipsis) {
			lastIdx := len(lines) - 1
			lines[lastIdx].tokens = ellipsizeRichLine(lines[lastIdx].tokens, opts.MaxWidth, opts.Overrun, opts.LineBreak, ellipsis, true, measure)
		}
		if opts.MaxWidth > 0 {
			for i := range lines {
				if measure(lines[i].tokens) > opts.MaxWidth {
					if opts.Overrun == OverrunClip {
						lines[i].tokens = clipRichLine(lines[i].tokens, opts.MaxWidth, measure)
					} else {
						lines[i].tokens = ellipsizeRichLine(lines[i].tokens, opts.MaxWidth, opts.Overrun, opts.LineBreak, ellipsis, false, measure)
					}
				}
			}
		}
	}
	return lines
}

func wrapRichArbitrary(para []indexedRichToken, maxWidth float32, measure func([]indexedRichToken) float32) [][]indexedRichToken {
	clean := visibleRichLine(para, false)
	clusters := groupRichClusters(clean)
	if len(clusters) == 0 {
		return [][]indexedRichToken{nil}
	}
	var lines [][]indexedRichToken
	var cur []indexedRichToken
	for _, cl := range clusters {
		if len(cur) == 0 {
			cur = append(cur, cl...)
			continue
		}
		cand := make([]indexedRichToken, 0, len(cur)+len(cl))
		cand = append(cand, cur...)
		cand = append(cand, cl...)
		if measure(cand) <= maxWidth {
			cur = cand
		} else {
			lines = append(lines, cur)
			cur = append([]indexedRichToken(nil), cl...)
		}
	}
	if len(cur) > 0 || len(lines) == 0 {
		lines = append(lines, cur)
	}
	return lines
}

func wrapRichParagraphUAX14(para []indexedRichToken, maxWidth float32, wrap Wrap, style LineBreakStyle, measure func([]indexedRichToken) float32) [][]indexedRichToken {
	runes := richRunes(para)
	segs := segmentRunes(runes, style)
	if len(segs) == 0 {
		return [][]indexedRichToken{nil}
	}

	var lines [][]indexedRichToken
	var curRaw []indexedRichToken
	isFirstLine := true

	flushLine := func(softBreak bool) {
		vis := visibleRichLine(curRaw, softBreak)
		lines = append(lines, vis)
		curRaw = nil
		isFirstLine = false
	}

	for idx, seg := range segs {
		segItems := para[seg.start:seg.end]
		segIsForcedBreak := seg.mandatory && idx < len(segs)-1
		if segIsForcedBreak {
			for len(segItems) > 0 && segItems[len(segItems)-1].token.Kind == TokenGlyph {
				r := segItems[len(segItems)-1].token.Rune
				if r == '\r' || r == '\n' || r == '\u0085' || r == '\u2028' || r == '\u2029' {
					segItems = segItems[:len(segItems)-1]
				} else {
					break
				}
			}
		}
		segHasVisible := len(trimRightRichSpace(segItems)) > 0

		if !segHasVisible {
			if len(curRaw) > 0 || isFirstLine {
				curRaw = append(curRaw, segItems...)
			}
			if segIsForcedBreak {
				flushLine(false)
			}
			continue
		}

		if len(curRaw) > 0 {
			candRaw := make([]indexedRichToken, 0, len(curRaw)+len(segItems))
			candRaw = append(candRaw, curRaw...)
			candRaw = append(candRaw, segItems...)
			candVis := visibleRichLine(candRaw, false)
			fits := measure(candVis) <= maxWidth
			trimmedCand := trimRightRichSpace(candRaw)
			if fits && len(trimmedCand) > 0 && isRichSoftHyphen(trimmedCand[len(trimmedCand)-1].token) && idx < len(segs)-1 {
				if measure(visibleRichLine(candRaw, true)) > maxWidth {
					nextItems := para[segs[idx+1].start:segs[idx+1].end]
					withNext := make([]indexedRichToken, 0, len(candRaw)+len(nextItems))
					withNext = append(withNext, candRaw...)
					withNext = append(withNext, nextItems...)
					if measure(visibleRichLine(withNext, false)) > maxWidth {
						fits = false
					}
				}
			}
			if fits {
				curRaw = candRaw
				if segIsForcedBreak {
					flushLine(false)
				}
				continue
			}

			if len(trimRightRichSpace(curRaw)) == 0 {
				curRaw = nil
			} else {
				flushLine(true)
			}
		}

		segVis := visibleRichLine(segItems, false)
		segFits := measure(segVis) <= maxWidth
		trimmedSeg := trimRightRichSpace(segItems)
		if segFits && len(trimmedSeg) > 0 && isRichSoftHyphen(trimmedSeg[len(trimmedSeg)-1].token) && idx < len(segs)-1 {
			if measure(visibleRichLine(segItems, true)) > maxWidth {
				nextItems := para[segs[idx+1].start:segs[idx+1].end]
				withNext := make([]indexedRichToken, 0, len(segItems)+len(nextItems))
				withNext = append(withNext, segItems...)
				withNext = append(withNext, nextItems...)
				if measure(visibleRichLine(withNext, false)) > maxWidth {
					segFits = false
				}
			}
		}
		if segFits || wrap == WrapWord {
			curRaw = append([]indexedRichToken(nil), segItems...)
		} else {
			trimmed := trimRightRichSpace(segItems)
			trailing := segItems[len(trimmed):]
			pieces := splitRichWordByCluster(trimmed, maxWidth, measure)
			for i := 0; i < len(pieces)-1; i++ {
				lines = append(lines, pieces[i])
				isFirstLine = false
			}
			curRaw = append(pieces[len(pieces)-1], trailing...)
		}

		if segIsForcedBreak {
			flushLine(false)
		}
	}

	if len(curRaw) > 0 || len(lines) == 0 {
		vis := visibleRichLine(curRaw, false)
		if len(vis) > 0 || len(lines) == 0 {
			lines = append(lines, vis)
		}
	}
	return lines
}

func splitRichWordByCluster(word []indexedRichToken, maxWidth float32, measure func([]indexedRichToken) float32) [][]indexedRichToken {
	clean := visibleRichLine(word, false)
	clusters := groupRichClusters(clean)
	if len(clusters) == 0 {
		return [][]indexedRichToken{nil}
	}
	var out [][]indexedRichToken
	var cur []indexedRichToken
	for _, cl := range clusters {
		if len(cur) == 0 {
			cur = append(cur, cl...)
			continue
		}
		cand := make([]indexedRichToken, 0, len(cur)+len(cl))
		cand = append(cand, cur...)
		cand = append(cand, cl...)
		if measure(cand) <= maxWidth {
			cur = cand
		} else {
			out = append(out, cur)
			cur = append([]indexedRichToken(nil), cl...)
		}
	}
	out = append(out, cur)
	return out
}

func clipRichLine(line []indexedRichToken, maxWidth float32, measure func([]indexedRichToken) float32) []indexedRichToken {
	if !finite32(maxWidth) || maxWidth <= 0 {
		return nil
	}
	if measure(line) <= maxWidth {
		return line
	}
	clusters := groupRichClusters(line)
	var cur []indexedRichToken
	for _, cl := range clusters {
		cand := make([]indexedRichToken, 0, len(cur)+len(cl))
		cand = append(cand, cur...)
		cand = append(cand, cl...)
		if measure(cand) <= maxWidth {
			cur = cand
		} else {
			break
		}
	}
	return trimRightRichSpace(cur)
}

func ellipsizeRichLine(line []indexedRichToken, maxWidth float32, mode Overrun, style LineBreakStyle, ellipsis string, forceEllipsis bool, measure func([]indexedRichToken) float32) []indexedRichToken {
	trimmed := trimRightRichSpace(line)
	ellToks := makeRichEllipsisTokens(trimmed, ellipsis)
	if !finite32(maxWidth) || maxWidth <= 0 {
		if forceEllipsis {
			return append(append([]indexedRichToken(nil), trimmed...), ellToks...)
		}
		return trimmed
	}
	if !forceEllipsis && measure(trimmed) <= maxWidth {
		return trimmed
	}
	if forceEllipsis {
		cand := make([]indexedRichToken, 0, len(trimmed)+len(ellToks))
		cand = append(cand, trimmed...)
		cand = append(cand, ellToks...)
		if measure(cand) <= maxWidth {
			return cand
		}
	}
	if measure(ellToks) > maxWidth {
		return nil
	}

	if mode == OverrunWordEllipsis {
		runes := richRunes(trimmed)
		segs := segmentRunes(runes, style)
		for i := len(segs) - 1; i > 0; i-- {
			prefix := trimRightRichSpace(trimmed[:segs[i].start])
			if len(prefix) == 0 {
				continue
			}
			el := makeRichEllipsisTokens(prefix, ellipsis)
			cand := make([]indexedRichToken, 0, len(prefix)+len(el))
			cand = append(cand, prefix...)
			cand = append(cand, el...)
			if measure(cand) <= maxWidth {
				return cand
			}
		}
	}

	clusters := groupRichClusters(trimmed)
	for n := len(clusters); n > 0; n-- {
		var prefix []indexedRichToken
		for _, cl := range clusters[:n] {
			prefix = append(prefix, cl...)
		}
		prefix = trimRightRichSpace(prefix)
		if len(prefix) == 0 {
			continue
		}
		el := makeRichEllipsisTokens(prefix, ellipsis)
		cand := make([]indexedRichToken, 0, len(prefix)+len(el))
		cand = append(cand, prefix...)
		cand = append(cand, el...)
		if measure(cand) <= maxWidth {
			return cand
		}
	}
	return ellToks
}

func resolveIconMetrics(icon Icon, tok RichToken, scale float32) (w, h, advance, baseOff float32) {
	iw, ih := icon.Width, icon.Height
	if iw <= 0 {
		if icon.Frame.Width > 0 {
			iw = icon.Frame.Width
		} else if icon.Frame.W > 0 {
			iw = icon.Frame.W
		} else if icon.Image.Size.Width > 0 {
			iw = float32(icon.Image.Size.Width)
		} else if icon.Image.Pixels != nil {
			iw = float32(icon.Image.Pixels.Bounds().Dx())
		}
	}
	if ih <= 0 {
		if icon.Frame.Height > 0 {
			ih = icon.Frame.Height
		} else if icon.Frame.H > 0 {
			ih = icon.Frame.H
		} else if icon.Image.Size.Height > 0 {
			ih = float32(icon.Image.Size.Height)
		} else if icon.Image.Pixels != nil {
			ih = float32(icon.Image.Pixels.Bounds().Dy())
		}
	}

	origW, origH := iw, ih
	if tok.IconWidth > 0 && tok.IconHeight > 0 {
		iw, ih = tok.IconWidth, tok.IconHeight
	} else if tok.IconWidth > 0 {
		if origW > 0 && origH > 0 {
			ih = origH * (tok.IconWidth / origW)
		} else {
			ih = tok.IconWidth
		}
		iw = tok.IconWidth
	} else if tok.IconHeight > 0 {
		if origW > 0 && origH > 0 {
			iw = origW * (tok.IconHeight / origH)
		} else {
			iw = tok.IconHeight
		}
		ih = tok.IconHeight
	}

	adv := iw
	if icon.Advance > 0 && tok.IconWidth == 0 {
		adv = icon.Advance
	}
	return iw * scale, ih * scale, adv * scale, icon.BaselineOffset * scale
}

func resolveBitmapStyleFont(base *Font, style RichStyle, opts RichOptions) (active *Font, fauxBold, fauxItalic bool) {
	if style.Bold && style.Italic {
		if opts.BoldItalicFont != nil {
			return opts.BoldItalicFont, false, false
		}
		if opts.BoldFont != nil {
			return opts.BoldFont, false, true
		}
		if opts.ItalicFont != nil {
			return opts.ItalicFont, true, false
		}
		return base, true, true
	}
	if style.Bold {
		if opts.BoldFont != nil {
			return opts.BoldFont, false, false
		}
		return base, true, false
	}
	if style.Italic {
		if opts.ItalicFont != nil {
			return opts.ItalicFont, false, false
		}
		return base, false, true
	}
	return base, false, false
}

func fontBase(f *Font) float32 {
	if f.Base > 0 {
		return f.Base
	}
	return f.LineHeight
}

// MeasureRich returns the bounding width and height of rt laid out with font and opts.
func MeasureRich(font *Font, rt RichText, opts RichOptions) core.Size {
	return LayoutRich(font, rt, opts).Size
}

// LayoutRich computes line wrapping, alignment, and per-glyph/per-icon placements
// for rt using bitmap font and opts.
//
// Inline icons are measured and wrapped identically to glyphs using their
// resolved advance width, and aligned to each line's baseline.
func LayoutRich(font *Font, rt RichText, opts RichOptions) RichLayout {
	if font == nil || len(rt.Tokens) == 0 || opts.Scale < 0 {
		return RichLayout{}
	}
	items, totalUnits := indexRichTokens(rt)
	if len(items) == 0 {
		return RichLayout{TotalUnits: totalUnits}
	}

	baseScale := resolveScale(opts.Scale)
	measureSeq := func(seq []indexedRichToken) float32 {
		var penX float32
		var prevRune rune
		var prevFont *Font
		var prevScale float32
		hasPrev := false
		for _, it := range seq {
			tok := it.token
			itemScale := baseScale * tok.Style.effectiveScale()
			switch tok.Kind {
			case TokenGlyph:
				if it.ligated {
					continue
				}
				af, _, _ := resolveBitmapStyleFont(font, tok.Style, opts)
				g, ok := af.Glyphs[tok.Rune]
				if !ok {
					af.logMissingGlyph(tok.Rune)
					hasPrev = false
					continue
				}
				if hasPrev && af == prevFont && itemScale == prevScale {
					penX += af.Kerning(prevRune, tok.Rune) * itemScale
				}
				penX += g.XAdvance * itemScale
				prevRune = tok.Rune
				prevFont = af
				prevScale = itemScale
				hasPrev = true
			case TokenIcon:
				hasPrev = false
				if opts.Icons == nil {
					continue
				}
				icon, ok := opts.Icons(tok.IconName)
				if !ok {
					continue
				}
				_, _, adv, _ := resolveIconMetrics(icon, tok, itemScale)
				penX += adv
			}
		}
		return penX
	}

	dir := opts.Direction
	if dir == DirectionAuto && opts.Options.Direction != DirectionAuto {
		dir = opts.Options.Direction
	}
	// Lines wrap at the widths they draw at, with their Arabic letters joined, and each wrapped line joins its letters on its own, so a letter at a line's end draws unjoined.
	measureJoined := func(seq []indexedRichToken) float32 {
		return measureSeq(shapeRichArabicLine(font, opts, seq))
	}
	wrapped := layoutRichLines(items, font.lineLayoutOptions(opts.Options), measureJoined)
	if len(wrapped) == 0 {
		return RichLayout{TotalUnits: totalUnits}
	}
	orderedLines := make([][]indexedRichToken, len(wrapped))
	lineDirs := make([]l10n.Direction, len(wrapped))
	for i, wl := range wrapped {
		baseDir := resolveBaseDirection(dir, wl.autoDir)
		lineDirs[i] = baseDir
		orderedLines[i] = reorderRichLine(shapeRichArabicLine(font, opts, wl.tokens), baseDir)
	}

	baseLineH := font.LineHeight * baseScale
	baseAscent := fontBase(font) * baseScale
	baseDescent := baseLineH - baseAscent
	if baseDescent < 0 {
		baseDescent = 0
	}

	layout := RichLayout{
		Lines:      make([]RichLine, 0, len(orderedLines)),
		TotalUnits: totalUnits,
	}

	var curY float32
	var maxLineW float32

	for lineIdx, line := range orderedLines {
		lineW := measureSeq(line)
		if lineW > maxLineW {
			maxLineW = lineW
		}
		startX := alignedX(0, lineW, opts.MaxWidth, resolveAlign(opts.Align, lineDirs[lineIdx]))

		// Compute line ascent and descent accommodating scaled glyphs and tall icons.
		ascent := baseAscent
		descent := baseDescent
		for _, it := range line {
			tok := it.token
			itemScale := baseScale * tok.Style.effectiveScale()
			switch tok.Kind {
			case TokenGlyph:
				af, _, _ := resolveBitmapStyleFont(font, tok.Style, opts)
				gAsc := fontBase(af) * itemScale
				gDesc := af.LineHeight*itemScale - gAsc
				if gDesc < 0 {
					gDesc = 0
				}
				if gAsc > ascent {
					ascent = gAsc
				}
				if gDesc > descent {
					descent = gDesc
				}
			case TokenIcon:
				if opts.Icons == nil {
					continue
				}
				icon, ok := opts.Icons(tok.IconName)
				if !ok {
					continue
				}
				_, ih, _, bOff := resolveIconMetrics(icon, tok, itemScale)
				iAsc := ih - bOff
				if iAsc > ascent {
					ascent = iAsc
				}
				if bOff > descent {
					descent = bOff
				}
			}
		}
		lineH := ascent + descent
		baselineY := curY + ascent

		layout.Lines = append(layout.Lines, RichLine{
			Index:    lineIdx,
			X:        startX,
			Y:        curY,
			Width:    lineW,
			Height:   lineH,
			Baseline: ascent,
		})

		var penX float32
		var prevRune rune
		var prevFont *Font
		var prevScale float32
		hasPrev := false

		for _, it := range line {
			tok := it.token
			itemScale := baseScale * tok.Style.effectiveScale()
			switch tok.Kind {
			case TokenGlyph:
				if it.ligated {
					continue
				}
				af, fauxB, fauxI := resolveBitmapStyleFont(font, tok.Style, opts)
				g, ok := af.Glyphs[tok.Rune]
				if !ok {
					af.logMissingGlyph(tok.Rune)
					hasPrev = false
					continue
				}
				if hasPrev && af == prevFont && itemScale == prevScale {
					penX += af.Kerning(prevRune, tok.Rune) * itemScale
				}
				if g.Frame.W > 0 && g.Frame.H > 0 {
					gTop := baselineY - fontBase(af)*itemScale + g.YOffset*itemScale
					layout.Placements = append(layout.Placements, RichPlacement{
						Index:      it.index,
						Kind:       TokenGlyph,
						Rune:       tok.Rune,
						Text:       string(tok.Rune),
						Glyph:      g,
						Font:       af,
						Style:      tok.Style,
						Scale:      itemScale,
						X:          startX + penX + g.XOffset*itemScale,
						Y:          gTop,
						W:          g.Frame.W * itemScale,
						H:          g.Frame.H * itemScale,
						BaselineY:  baselineY,
						Line:       lineIdx,
						FauxBold:   fauxB,
						FauxItalic: fauxI,
					})
				}
				penX += g.XAdvance * itemScale
				prevRune = tok.Rune
				prevFont = af
				prevScale = itemScale
				hasPrev = true

			case TokenIcon:
				hasPrev = false
				if opts.Icons == nil {
					continue
				}
				icon, ok := opts.Icons(tok.IconName)
				if !ok {
					continue
				}
				iw, ih, adv, bOff := resolveIconMetrics(icon, tok, itemScale)
				if iw > 0 && ih > 0 {
					iconY := baselineY - ih + bOff
					layout.Placements = append(layout.Placements, RichPlacement{
						Index:     it.index,
						Kind:      TokenIcon,
						Icon:      icon,
						Style:     tok.Style,
						Scale:     itemScale,
						X:         startX + penX,
						Y:         iconY,
						W:         iw,
						H:         ih,
						BaselineY: baselineY,
						Line:      lineIdx,
					})
				}
				penX += adv
			}
		}

		curY += lineH
		if lineIdx+1 < len(wrapped) {
			curY += opts.LineSpacing
		}
	}

	layout.Size = core.Size{
		Width:  core.Points(maxLineW),
		Height: core.Points(curY),
	}
	return layout
}

// --- Platform Text Rich Layout & Drawing ---

func resolveRichPlatformFont(base core.Font, style RichStyle, extraScale float32) core.Font {
	f := resolvePlatformFont(base)
	scale := style.effectiveScale() * extraScale
	if scale != 1 {
		f.Size = core.Points(float32(f.Size) * scale)
	}
	if style.Bold {
		f.Weight = core.FontWeightBold
	}
	if style.Italic {
		f.Italic = true
	}
	return f
}

func platformFontMetrics(d *core.Drawing, f core.Font, lineHeightOverride float32) (lineH, ascent, descent float32) {
	m := d.TextMetrics("Mg", f)
	ascent = m.Ascent
	descent = m.Descent
	lineH = m.LineHeight
	if lineH <= 0 {
		if ascent+descent > 0 {
			lineH = ascent + descent
		} else {
			lineH = float32(f.Size) * 1.2
		}
	}
	if ascent <= 0 {
		ascent = lineH * 0.8
	}
	if descent <= 0 {
		descent = lineH - ascent
		if descent < 0 {
			descent = 0
		}
	}
	if lineHeightOverride > 0 {
		ratio := lineHeightOverride / lineH
		lineH = lineHeightOverride
		ascent *= ratio
		descent = lineH - ascent
		if descent < 0 {
			descent = 0
		}
	}
	return lineH, ascent, descent
}

// LayoutRichPlatform lays out rt using platform text measurements from d,
// treating inline icons as glyphs aligned to the text baseline.
func LayoutRichPlatform(d *core.Drawing, rt RichText, style PlatformStyle, opts RichOptions) RichLayout {
	if d == nil || len(rt.Tokens) == 0 || opts.Scale < 0 || style.Alpha < 0 || opts.Alpha < 0 {
		return RichLayout{}
	}
	items, totalUnits := indexRichTokens(rt)
	if len(items) == 0 {
		return RichLayout{TotalUnits: totalUnits, isPlatform: true}
	}

	baseScale := resolveScale(opts.Scale)
	maxWidth := style.MaxWidth
	if maxWidth <= 0 {
		maxWidth = opts.MaxWidth
	}
	align := style.Align
	if align == AlignLeft && opts.Align != AlignLeft {
		align = opts.Align
	}
	lineSpacing := style.LineSpacing
	if lineSpacing == 0 {
		lineSpacing = opts.LineSpacing
	}

	baseFont := resolvePlatformFont(style.Font)
	baseLineH, baseAsc, baseDesc := platformFontMetrics(d, resolveRichPlatformFont(baseFont, RichStyle{Scale: 1}, baseScale), style.LineHeight*baseScale)

	measureSeq := func(seq []indexedRichToken) float32 {
		var width float32
		var runBuf strings.Builder
		var runFont core.Font
		inRun := false
		flushRun := func() {
			if !inRun {
				return
			}
			width += d.MeasureText(runBuf.String(), runFont)
			runBuf.Reset()
			inRun = false
		}
		for _, it := range seq {
			tok := it.token
			switch tok.Kind {
			case TokenGlyph:
				pf := resolveRichPlatformFont(baseFont, tok.Style, baseScale)
				if inRun && pf.Equal(runFont) {
					runBuf.WriteRune(tok.Rune)
				} else {
					flushRun()
					runFont = pf
					runBuf.WriteRune(tok.Rune)
					inRun = true
				}
			case TokenIcon:
				flushRun()
				if opts.Icons == nil {
					continue
				}
				icon, ok := opts.Icons(tok.IconName)
				if !ok {
					continue
				}
				_, _, adv, _ := resolveIconMetrics(icon, tok, baseScale*tok.Style.effectiveScale())
				width += adv
			}
		}
		flushRun()
		return width
	}

	wrapMode := style.Wrap
	if wrapMode == WrapDefault {
		wrapMode = opts.Wrap
	}
	lineBreak := style.LineBreak
	if lineBreak == LineBreakStrict {
		lineBreak = opts.LineBreak
	}
	overrun := style.Overrun
	if overrun == OverrunNone {
		overrun = opts.Overrun
	}
	maxLines := style.MaxLines
	if maxLines <= 0 {
		maxLines = opts.MaxLines
	}
	dir := opts.Direction
	if dir == DirectionAuto && opts.Options.Direction != DirectionAuto {
		dir = opts.Options.Direction
	}
	if dir == DirectionAuto && style.Direction != DirectionAuto {
		dir = style.Direction
	}
	wrapped := layoutRichLines(items, LineLayoutOptions{
		MaxWidth:  maxWidth,
		Wrap:      wrapMode,
		LineBreak: lineBreak,
		Overrun:   overrun,
		MaxLines:  maxLines,
		Ellipsis:  "…",
	}, measureSeq)
	if len(wrapped) == 0 {
		return RichLayout{TotalUnits: totalUnits, isPlatform: true}
	}
	iconAdvance := func(tok RichToken) (float32, bool) {
		if opts.Icons == nil {
			return 0, false
		}
		icon, ok := opts.Icons(tok.IconName)
		if !ok {
			return 0, false
		}
		_, _, adv, _ := resolveIconMetrics(icon, tok, baseScale*tok.Style.effectiveScale())
		return adv, true
	}

	// Compute vertical shift of line 0 relative to pos.Y based on style.Baseline.
	var firstLineOffsetY float32
	switch style.Baseline {
	case core.BaselineTop, core.BaselineHanging:
		firstLineOffsetY = 0
	case core.BaselineMiddle:
		firstLineOffsetY = -baseLineH / 2
	case core.BaselineBottom, core.BaselineIdeographic:
		firstLineOffsetY = -baseLineH
	default: // BaselineAlphabetic
		firstLineOffsetY = -baseAsc
	}

	defColor := style.Color
	if defColor == 0 {
		defColor = opts.Color
	}
	effAlpha := resolveAlpha(style.Alpha) * resolveAlpha(opts.Alpha)

	layout := RichLayout{
		Lines:           make([]RichLine, 0, len(wrapped)),
		TotalUnits:      totalUnits,
		isPlatform:      true,
		platformColor:   defColor,
		platformAlpha:   effAlpha,
		platformEffects: mergeTextEffects(style.Effects, opts.Effects),
	}

	curY := firstLineOffsetY
	var maxLineW float32
	var totalH float32

	for lineIdx, wl := range wrapped {
		line := wl.tokens
		baseDir := resolveBaseDirection(dir, wl.autoDir)
		items := shapePlatformLine(d, line, baseDir, baseFont, baseScale, iconAdvance)
		var lineW float32
		for _, item := range items {
			lineW += item.width
		}
		if lineW > maxLineW {
			maxLineW = lineW
		}
		startX := alignedX(0, lineW, maxWidth, resolveAlign(align, baseDir))

		ascent := baseAsc
		descent := baseDesc
		for _, it := range line {
			tok := it.token
			itemScale := baseScale * tok.Style.effectiveScale()
			switch tok.Kind {
			case TokenGlyph:
				pf := resolveRichPlatformFont(baseFont, tok.Style, baseScale)
				_, gAsc, gDesc := platformFontMetrics(d, pf, style.LineHeight*itemScale)
				if gAsc > ascent {
					ascent = gAsc
				}
				if gDesc > descent {
					descent = gDesc
				}
			case TokenIcon:
				if opts.Icons == nil {
					continue
				}
				icon, ok := opts.Icons(tok.IconName)
				if !ok {
					continue
				}
				_, ih, _, bOff := resolveIconMetrics(icon, tok, itemScale)
				if ih-bOff > ascent {
					ascent = ih - bOff
				}
				if bOff > descent {
					descent = bOff
				}
			}
		}
		lineH := ascent + descent
		baselineY := curY + ascent

		layout.Lines = append(layout.Lines, RichLine{
			Index:    lineIdx,
			X:        startX,
			Y:        curY,
			Width:    lineW,
			Height:   lineH,
			Baseline: ascent,
		})

		penX := startX
		for _, item := range items {
			if item.icon == nil {
				run := item.run
				run.x = penX
				run.baselineY = baselineY
				_, gAsc, gDesc := platformFontMetrics(d, run.font, 0)
				// Placements go left to right: a right-to-left run's logical clusters in reverse.
				for k := range run.clusters {
					c := len(run.clusters) - 1 - k
					if !run.rtl {
						c = k
					}
					cl := &run.clusters[c]
					if cl.text == " " || cl.text == "\t" {
						continue
					}
					r, _ := utf8.DecodeRuneInString(cl.text)
					cl.placement = len(layout.Placements)
					layout.Placements = append(layout.Placements, RichPlacement{
						Index:        cl.index,
						Kind:         TokenGlyph,
						Rune:         r,
						Text:         cl.text,
						Style:        cl.style,
						Scale:        baseScale * cl.style.effectiveScale(),
						X:            penX + run.clusterX(*cl),
						Y:            baselineY - gAsc,
						W:            cl.end - cl.start,
						H:            gAsc + gDesc,
						BaselineY:    baselineY,
						Line:         lineIdx,
						PlatformFont: run.font,
						isPlatform:   true,
					})
				}
				layout.platformRuns = append(layout.platformRuns, run)
				penX += item.width
				continue
			}
			tok := item.icon.token
			itemScale := baseScale * tok.Style.effectiveScale()
			icon, _ := opts.Icons(tok.IconName)
			iw, ih, _, bOff := resolveIconMetrics(icon, tok, itemScale)
			if iw > 0 && ih > 0 {
				layout.Placements = append(layout.Placements, RichPlacement{
					Index:      item.icon.index,
					Kind:       TokenIcon,
					Icon:       icon,
					Style:      tok.Style,
					Scale:      itemScale,
					X:          penX,
					Y:          baselineY - ih + bOff,
					W:          iw,
					H:          ih,
					BaselineY:  baselineY,
					Line:       lineIdx,
					isPlatform: true,
				})
			}
			penX += item.width
		}

		curY += lineH
		totalH += lineH
		if lineIdx+1 < len(wrapped) {
			curY += lineSpacing
			totalH += lineSpacing
		}
	}

	layout.Size = core.Size{
		Width:  core.Points(maxLineW),
		Height: core.Points(totalH),
	}
	return layout
}

// --- Drawing & Batching ---

// DrawRich lays out and draws rt at pos into d.
//
// When font is non-nil, bitmap glyph rendering is used (with cached pixel
// tinting for colored spans when the page image provides Pixels or Data, and
// sprite.Batch grouping for glyphs and inline icons). When font is nil and
// opts.Platform is set, platform-text rich span rendering is used.
func DrawRich(d *core.Drawing, font *Font, rt RichText, pos core.Point, opts RichOptions) {
	if d == nil || len(rt.Tokens) == 0 || opts.Scale < 0 || opts.Alpha < 0 {
		return
	}
	if font == nil {
		if opts.Platform != nil {
			DrawRichPlatform(d, rt, pos, *opts.Platform, opts)
		}
		return
	}
	layout := LayoutRich(font, rt, opts)
	DrawRichLayout(d, layout, pos, opts)
}

// DrawRichPlatform lays out and draws rt at pos into d using platform text
// (core.Drawing.FillText) for styled text spans and inline images/atlas frames
// for icons.
func DrawRichPlatform(d *core.Drawing, rt RichText, pos core.Point, style PlatformStyle, opts RichOptions) {
	if d == nil || len(rt.Tokens) == 0 || style.Alpha < 0 || opts.Alpha < 0 || opts.Scale < 0 {
		return
	}
	layout := LayoutRichPlatform(d, rt, style, opts)
	drawRichLayoutLimit(d, layout, pos, opts, -1)
}

// DrawRichLayout draws a previously computed RichLayout at pos into d,
// applying per-glyph effects evaluated at opts.Elapsed.
func DrawRichLayout(d *core.Drawing, layout RichLayout, pos core.Point, opts RichOptions) {
	drawRichLayoutLimit(d, layout, pos, opts, -1)
}

// AppendRichToBatch appends sprites from layout whose resolved atlas matches
// batch.Atlas (both bitmap glyphs and inline icons on that atlas) into batch,
// positioned at pos with per-glyph effects evaluated at opts.Elapsed.
//
// It returns the number of sprites appended to batch. Placements requiring a
// different atlas or faux-italic shear transform are skipped.
func AppendRichToBatch(batch *sprite.Batch, layout RichLayout, pos core.Point, opts RichOptions) int {
	if batch == nil || batch.Atlas == nil || len(layout.Placements) == 0 || opts.Alpha < 0 || opts.Scale < 0 {
		return 0
	}
	ox, oy := float32(pos.X), float32(pos.Y)
	alpha := resolveAlpha(opts.Alpha)
	appended := 0

	for _, p := range layout.Placements {
		if p.isPlatform || p.FauxItalic {
			continue
		}
		dx, dy, colOverride := evalPlacementEffect(p, opts.Elapsed)
		effColor := resolvePlacementColor(p, opts.Color, colOverride)

		atlas, sp, ok := buildPlacementSprite(p, ox+dx, oy+dy, alpha, effColor, opts.Z)
		if !ok || atlas == nil {
			continue
		}
		if atlas != batch.Atlas && !atlas.Image.Same(batch.Atlas.Image) {
			continue
		}
		spCopy := sp
		batch.Sprites = append(batch.Sprites, &spCopy)
		appended++

		if p.Kind == TokenGlyph && p.FauxBold {
			boldSp := sp
			boldSp.X += p.Scale
			batch.Sprites = append(batch.Sprites, &boldSp)
			appended++
		}
	}
	return appended
}

func drawRichLayoutLimit(d *core.Drawing, layout RichLayout, pos core.Point, opts RichOptions, visibleLimit int) {
	if d == nil || len(layout.Placements) == 0 || opts.Alpha < 0 || opts.Scale < 0 {
		return
	}
	if layout.isPlatform {
		drawPlatformRichLayout(d, layout, pos, opts, visibleLimit)
		return
	}
	drawBitmapRichLayout(d, layout, pos, opts, visibleLimit)
}

func drawBitmapRichLayout(d *core.Drawing, layout RichLayout, pos core.Point, opts RichOptions, visibleLimit int) {
	ox, oy := float32(pos.X), float32(pos.Y)
	baseAlpha := resolveAlpha(opts.Alpha)

	hasAnyShadow := false
	hasAnyOutline := false
	hasAnyLine := false
	for _, p := range layout.Placements {
		if visibleLimit >= 0 && p.Index >= visibleLimit {
			continue
		}
		if p.Kind != TokenGlyph {
			continue
		}
		fx := mergeTextEffects(opts.Effects, p.Style.Effects)
		if fx.hasShadow() {
			hasAnyShadow = true
		}
		if fx.hasOutline() {
			hasAnyOutline = true
		}
		if fx.Underline || fx.Strike {
			hasAnyLine = true
		}
	}

	drawGlyphSilhouette := func(p RichPlacement, dx, dy float32, radius int, col core.Color, outlinePts float32, stampFallback bool) {
		if p.Font == nil {
			return
		}
		atlas := p.Font.Pages[p.Glyph.Page]
		if atlas == nil {
			return
		}
		if entry, ok := p.Font.cachedGlyphSilhouette(atlas, p.Glyph, radius, col); ok {
			padPts := float32(entry.pad) * p.Scale
			d.DrawImageFrom(
				entry.img,
				0, 0, entry.w, entry.h,
				ox+p.X+dx-padPts, oy+p.Y+dy-padPts,
				entry.w*p.Scale, entry.h*p.Scale,
			)
			return
		}
		frame := p.Glyph.Frame
		if stampFallback && outlinePts > 0 {
			for _, dir := range bitmapOutlineFallbackDirs {
				d.DrawTintedImageFrom(
					atlas.Image, col,
					frame.X, frame.Y, frame.W, frame.H,
					ox+p.X+dx+dir[0]*outlinePts, oy+p.Y+dy+dir[1]*outlinePts,
					p.W, p.H,
				)
			}
		} else {
			d.DrawTintedImageFrom(
				atlas.Image, col,
				frame.X, frame.Y, frame.W, frame.H,
				ox+p.X+dx, oy+p.Y+dy,
				p.W, p.H,
			)
		}
	}

	drawRichBitmapDecorations := func(mode uint8) {
		// mode 0 = shadow, 1 = outline, 2 = fill
		if !hasAnyLine {
			return
		}
		for _, p := range layout.Placements {
			if visibleLimit >= 0 && p.Index >= visibleLimit {
				continue
			}
			if p.Kind != TokenGlyph || p.Font == nil {
				continue
			}
			fx := mergeTextEffects(opts.Effects, p.Style.Effects)
			if !fx.Underline && !fx.Strike {
				continue
			}
			dx, dy, colOverride := evalPlacementEffect(p, opts.Elapsed)
			var col core.Color
			var offX, offY, pad float32
			switch mode {
			case 0:
				if !fx.hasShadow() {
					continue
				}
				col = fx.ShadowColor
				offX, offY = float32(fx.Shadow.X), float32(fx.Shadow.Y)
				if fx.hasOutline() {
					pad = fx.Outline
				}
			case 1:
				if !fx.hasOutline() {
					continue
				}
				col = fx.OutlineColor
				pad = fx.Outline
			default:
				col = resolvePlacementColor(p, opts.Color, colOverride)
				if col == 0 {
					col = core.RGB(0xffffff)
				}
			}
			if col&0xff == 0 {
				continue
			}
			lineTop := oy + p.BaselineY - p.Font.Base*p.Scale + dy
			if p.Font.Base <= 0 {
				lineTop = oy + p.Y + dy
			}
			dm := bitmapDecorationMetrics(lineTop, p.Font.LineHeight, p.Font.Base, p.Scale)
			spanW := p.Glyph.XAdvance * p.Scale
			if spanW <= 0 {
				spanW = p.W
			}
			spanX := ox + p.X - p.Glyph.XOffset*p.Scale + dx
			d.Save()
			if baseAlpha < 1 {
				d.SetAlpha(baseAlpha)
			}
			d.SetFillColor(col)
			if fx.Underline {
				d.FillRect(spanX+offX-pad, dm.underlineY+offY-pad, spanW+2*pad, dm.thickness+2*pad)
			}
			if fx.Strike {
				d.FillRect(spanX+offX-pad, dm.strikeY+offY-pad, spanW+2*pad, dm.thickness+2*pad)
			}
			d.Restore()
		}
	}

	if hasAnyShadow {
		if baseAlpha < 1 {
			d.Save()
			d.SetAlpha(baseAlpha)
		}
		for _, p := range layout.Placements {
			if visibleLimit >= 0 && p.Index >= visibleLimit {
				continue
			}
			if p.Kind != TokenGlyph {
				continue
			}
			fx := mergeTextEffects(opts.Effects, p.Style.Effects)
			if !fx.hasShadow() {
				continue
			}
			dx, dy, _ := evalPlacementEffect(p, opts.Elapsed)
			radius := 0
			if fx.hasOutline() {
				radius = bitmapOutlineRadius(fx.Outline, p.Scale)
			}
			drawGlyphSilhouette(p, dx+float32(fx.Shadow.X), dy+float32(fx.Shadow.Y), radius, fx.ShadowColor, fx.Outline, fx.hasOutline())
		}
		if baseAlpha < 1 {
			d.Restore()
		}
		drawRichBitmapDecorations(0)
	}

	if hasAnyOutline {
		if baseAlpha < 1 {
			d.Save()
			d.SetAlpha(baseAlpha)
		}
		for _, p := range layout.Placements {
			if visibleLimit >= 0 && p.Index >= visibleLimit {
				continue
			}
			if p.Kind != TokenGlyph {
				continue
			}
			fx := mergeTextEffects(opts.Effects, p.Style.Effects)
			if !fx.hasOutline() {
				continue
			}
			dx, dy, _ := evalPlacementEffect(p, opts.Elapsed)
			radius := bitmapOutlineRadius(fx.Outline, p.Scale)
			drawGlyphSilhouette(p, dx, dy, radius, fx.OutlineColor, fx.Outline, true)
		}
		if baseAlpha < 1 {
			d.Restore()
		}
		drawRichBitmapDecorations(1)
	}

	var curBatch *sprite.Batch
	flushBatch := func() {
		if curBatch != nil && len(curBatch.Sprites) > 0 {
			curBatch.Draw(d)
		}
		curBatch = nil
	}

	for _, p := range layout.Placements {
		if visibleLimit >= 0 && p.Index >= visibleLimit {
			continue
		}
		dx, dy, colOverride := evalPlacementEffect(p, opts.Elapsed)
		effColor := resolvePlacementColor(p, opts.Color, colOverride)
		px := ox + p.X + dx
		py := oy + p.Y + dy

		if p.Kind == TokenIcon && p.Icon.Frame.W <= 0 && p.Icon.Frame.H <= 0 {
			flushBatch()
			img := resolveIconImage(p.Icon)
			if img.Empty() || p.W <= 0 || p.H <= 0 {
				continue
			}
			if baseAlpha < 1 {
				d.Save().SetAlpha(baseAlpha).DrawImageIn(img, px, py, p.W, p.H).Restore()
			} else {
				d.DrawImageIn(img, px, py, p.W, p.H)
			}
			continue
		}

		atlas, sp, ok := buildPlacementSprite(p, ox+dx, oy+dy, baseAlpha, effColor, opts.Z)
		if !ok || atlas == nil {
			continue
		}

		if p.Kind == TokenGlyph && p.FauxItalic {
			flushBatch()
			drawShearedSprite(d, atlas.Image, sp, oy+p.BaselineY+dy)
			if p.FauxBold {
				boldSp := sp
				boldSp.X += p.Scale
				drawShearedSprite(d, atlas.Image, boldSp, oy+p.BaselineY+dy)
			}
			continue
		}

		if curBatch == nil || (curBatch.Atlas != atlas && !curBatch.Atlas.Image.Same(atlas.Image)) {
			flushBatch()
			curBatch = &sprite.Batch{Atlas: atlas}
		}
		spCopy := sp
		curBatch.Sprites = append(curBatch.Sprites, &spCopy)
		if p.Kind == TokenGlyph && p.FauxBold {
			boldSp := sp
			boldSp.X += p.Scale
			curBatch.Sprites = append(curBatch.Sprites, &boldSp)
		}
	}
	flushBatch()
	drawRichBitmapDecorations(2)
}

func drawShearedSprite(d *core.Drawing, img core.ImageSource, sp sprite.Sprite, baselineY float32) {
	f := sp.Frame
	if f.W <= 0 || f.H <= 0 || sp.Alpha <= 0 || sp.ScaleX == 0 || sp.ScaleY == 0 {
		return
	}
	w := f.W * sp.ScaleX
	h := f.H * sp.ScaleY
	// Horizontal shear anchored vertically at baselineY:
	// x' = x - fauxItalicShear*(y - baselineY) = x - fauxItalicShear*y + fauxItalicShear*baselineY
	d.Save()
	if sp.Alpha < 1 {
		d.SetAlpha(sp.Alpha)
	}
	d.Transform(1, 0, -fauxItalicShear, 1, fauxItalicShear*baselineY, 0)
	d.DrawImageFrom(img, f.X, f.Y, f.W, f.H, sp.X, sp.Y, w, h)
	d.Restore()
}

func drawPlatformRichLayout(d *core.Drawing, layout RichLayout, pos core.Point, opts RichOptions, visibleLimit int) {
	ox, oy := float32(pos.X), float32(pos.Y)
	alpha := layout.platformAlpha
	if alpha <= 0 {
		alpha = resolveAlpha(opts.Alpha)
	}
	if alpha <= 0 {
		return
	}
	defColor := layout.platformColor
	if defColor == 0 {
		defColor = opts.Color
	}

	d.Save()
	if alpha < 1 {
		d.SetAlpha(alpha)
	}
	d.SetTextAlign(core.TextAlignLeft)
	d.SetTextBaseline(core.BaselineAlphabetic)

	var lastColor core.Color
	hasLastColor := false
	colorSaved := false

	applyColor := func(c core.Color) {
		if c == 0 {
			if colorSaved {
				d.Restore()
				colorSaved = false
				hasLastColor = false
				lastColor = 0
			}
			return
		}
		if defColor == 0 && !colorSaved {
			d.Save()
			colorSaved = true
		}
		if !hasLastColor || lastColor != c {
			d.SetFillColor(c)
			lastColor = c
			hasLastColor = true
		}
	}

	defEffects := mergeTextEffects(layout.platformEffects, opts.Effects)

	drawPlatformSpan := func(txt string, sx, baseY, spanW float32, pf core.Font, col core.Color, fx TextEffects) {
		if fx.IsZero() {
			applyColor(col)
			d.FillText(txt, sx, baseY, pf)
			return
		}
		d.Save()
		if col != 0 {
			d.SetFillColor(col)
		}
		hasShadow := fx.hasShadow()
		hasOutline := fx.hasOutline()
		hasLines := fx.Underline || fx.Strike
		var dm lineDecorationMetrics
		if hasLines {
			m := d.TextMetrics("Mg", pf)
			dm = platformDecorationMetrics(baseY, m.Ascent, m.Descent, float32(pf.Size))
		}
		if hasShadow {
			blur := fx.ShadowBlur
			if !finite32(blur) || blur < 0 {
				blur = 0
			}
			d.SetShadow(fx.ShadowColor, float32(fx.Shadow.X), float32(fx.Shadow.Y), blur)
		}
		if hasOutline {
			d.SetStrokeColor(fx.OutlineColor).
				SetLineWidth(fx.Outline*2).
				SetLineJoin(core.JoinRound).
				StrokeText(txt, sx, baseY, pf)
			if hasLines && spanW > 0 {
				d.Save().SetFillColor(fx.OutlineColor)
				if fx.Underline {
					d.FillRect(sx-fx.Outline, dm.underlineY-fx.Outline, spanW+2*fx.Outline, dm.thickness+2*fx.Outline)
				}
				if fx.Strike {
					d.FillRect(sx-fx.Outline, dm.strikeY-fx.Outline, spanW+2*fx.Outline, dm.thickness+2*fx.Outline)
				}
				d.Restore()
			}
			if hasShadow {
				d.SetShadow(core.Transparent, 0, 0, 0)
			}
		}
		d.FillText(txt, sx, baseY, pf)
		if hasLines && spanW > 0 {
			if fx.Underline {
				d.FillRect(sx, dm.underlineY, spanW, dm.thickness)
			}
			if fx.Strike {
				d.FillRect(sx, dm.strikeY, spanW, dm.thickness)
			}
		}
		d.Restore()
	}

	for _, p := range layout.Placements {
		if p.Kind != TokenIcon || (visibleLimit >= 0 && p.Index >= visibleLimit) {
			continue
		}
		dx, dy, _ := evalPlacementEffect(p, opts.Elapsed)
		drawInlineIconDirect(d, p.Icon, ox+p.X+dx, oy+p.Y+dy, p.W, p.H)
	}

	// Each run draws as few spans as its colors and effects allow, so the platform shapes them whole; a cluster with a per-glyph effect draws on its own at its animated offset.
	for _, run := range layout.platformRuns {
		visible := func(c platformCluster) bool { return visibleLimit < 0 || c.index < visibleLimit }
		for a := 0; a < len(run.clusters); {
			c := run.clusters[a]
			if !visible(c) {
				a++
				continue
			}
			spanFX := mergeTextEffects(defEffects, c.style.Effects)
			if c.style.Effect.Kind != EffectNone {
				if c.placement >= 0 {
					p := layout.Placements[c.placement]
					dx, dy, colOverride := evalPlacementEffect(p, opts.Elapsed)
					drawPlatformSpan(run.spanText(a, a+1), ox+p.X+dx, oy+p.BaselineY+dy, p.W, run.font, resolvePlacementColor(p, defColor, colOverride), spanFX)
				}
				a++
				continue
			}
			spanColor := resolveStyleColor(c.style, defColor)
			b := a + 1
			for b < len(run.clusters) {
				next := run.clusters[b]
				if !visible(next) || next.style.Effect.Kind != EffectNone || resolveStyleColor(next.style, defColor) != spanColor || mergeTextEffects(defEffects, next.style.Effects) != spanFX {
					break
				}
				b++
			}
			width := run.clusters[b-1].end - c.start
			x := run.x + c.start
			if run.rtl {
				x = run.x + run.width - run.clusters[b-1].end
			}
			drawPlatformSpan(run.spanText(a, b), ox+x, oy+run.baselineY, width, run.font, spanColor, spanFX)
			a = b
		}
	}

	if colorSaved {
		d.Restore()
	}
	d.Restore()
}

func drawInlineIconDirect(d *core.Drawing, icon Icon, x, y, w, h float32) {
	if w <= 0 || h <= 0 {
		return
	}
	img := resolveIconImage(icon)
	if img.Empty() {
		return
	}
	if icon.Frame.W > 0 && icon.Frame.H > 0 {
		d.DrawImageFrom(img, icon.Frame.X, icon.Frame.Y, icon.Frame.W, icon.Frame.H, x, y, w, h)
		return
	}
	d.DrawImageIn(img, x, y, w, h)
}

func resolveIconImage(icon Icon) core.ImageSource {
	if !icon.Image.Empty() {
		return icon.Image
	}
	if icon.Atlas != nil {
		return icon.Atlas.Image
	}
	return core.ImageSource{}
}

func evalPlacementEffect(p RichPlacement, elapsed float32) (dx, dy float32, colorOverride *core.Color) {
	if p.Style.Effect.Kind == EffectNone {
		return 0, 0, nil
	}
	return EvalGlyphTransform(p.Style.Effect, p.Index, elapsed)
}

func resolvePlacementColor(p RichPlacement, defaultColor core.Color, override *core.Color) core.Color {
	if override != nil && *override != 0 {
		return *override
	}
	return resolveStyleColor(p.Style, defaultColor)
}

func resolveStyleColor(style RichStyle, defaultColor core.Color) core.Color {
	if style.Color != 0 {
		return style.Color
	}
	return defaultColor
}

func buildPlacementSprite(p RichPlacement, ox, oy, baseAlpha float32, effColor core.Color, z int) (*sprite.Atlas, sprite.Sprite, bool) {
	switch p.Kind {
	case TokenGlyph:
		if p.Font == nil {
			return nil, sprite.Sprite{}, false
		}
		atlas := p.Font.Pages[p.Glyph.Page]
		if atlas == nil {
			return nil, sprite.Sprite{}, false
		}
		alpha := baseAlpha
		if effColor != 0 {
			tinted, applied := getTintedAtlas(atlas, effColor)
			if applied {
				atlas = tinted
			} else {
				// URI-only page image without in-memory pixels: honor the color's alpha channel.
				_, _, _, ca := effColor.Components()
				alpha *= float32(ca)
			}
		}
		sp := sprite.NewSprite(p.Glyph.Frame)
		sp.X = ox + p.X
		sp.Y = oy + p.Y
		sp.ScaleX = p.Scale
		sp.ScaleY = p.Scale
		sp.Alpha = alpha
		sp.Z = z
		return atlas, sp, true

	case TokenIcon:
		img := resolveIconImage(p.Icon)
		if img.Empty() || p.W <= 0 || p.H <= 0 || p.Icon.Frame.W <= 0 || p.Icon.Frame.H <= 0 {
			return nil, sprite.Sprite{}, false
		}
		atlas := p.Icon.Atlas
		if atlas == nil {
			atlas = &sprite.Atlas{Image: img}
		}
		frame := p.Icon.Frame
		// Strip trim offsets so icon draws precisely inside (p.X, p.Y, p.W, p.H).
		frame.OffsetX = 0
		frame.OffsetY = 0
		frame.Width = frame.W
		frame.Height = frame.H

		sp := sprite.NewSprite(frame)
		sp.X = ox + p.X
		sp.Y = oy + p.Y
		sp.ScaleX = p.W / frame.W
		sp.ScaleY = p.H / frame.H
		sp.Alpha = baseAlpha
		sp.Z = z
		return atlas, sp, true

	default:
		return nil, sprite.Sprite{}, false
	}
}

// --- Tinted Bitmap Atlas Cache ---

type tintCacheKey struct {
	pixels  *image.RGBA
	version uint64
	uri     string
	dataLen int
	dataPtr *byte
	color   core.Color
}

var (
	tintCacheMu sync.Mutex
	tintCache   = make(map[tintCacheKey]*sprite.Atlas)
)

// getTintedAtlas returns a cached pixel-tinted copy of atlas for color when
// atlas.Image has in-memory Pixels or decodable Data bytes.
func getTintedAtlas(atlas *sprite.Atlas, color core.Color) (*sprite.Atlas, bool) {
	if atlas == nil || color == 0 {
		return atlas, false
	}
	// Opaque white leaves pixels unchanged.
	if color == core.RGB(0xffffff) {
		return atlas, true
	}

	img := atlas.Image
	if img.Pixels == nil && len(img.Data) == 0 {
		return atlas, false
	}

	var dataPtr *byte
	if len(img.Data) > 0 {
		dataPtr = &img.Data[0]
	}
	key := tintCacheKey{
		pixels:  img.Pixels,
		version: img.Version,
		uri:     img.URI,
		dataLen: len(img.Data),
		dataPtr: dataPtr,
		color:   color,
	}

	tintCacheMu.Lock()
	if cached, ok := tintCache[key]; ok {
		tintCacheMu.Unlock()
		return cached, true
	}
	tintCacheMu.Unlock()

	srcRGBA := img.Pixels
	if srcRGBA == nil && len(img.Data) > 0 {
		decoded, _, err := image.Decode(bytes.NewReader(img.Data))
		if err != nil {
			return atlas, false
		}
		if rgba, ok := decoded.(*image.RGBA); ok {
			srcRGBA = rgba
		} else {
			b := decoded.Bounds()
			dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
			imagedraw.Draw(dst, dst.Bounds(), decoded, b.Min, imagedraw.Src)
			srcRGBA = dst
		}
	}
	if srcRGBA == nil {
		return atlas, false
	}

	tintedRGBA := tintRGBA(srcRGBA, color)
	tintedAtlas := &sprite.Atlas{
		Image: core.ImageSource{
			Pixels: tintedRGBA,
			Size:   img.Size,
		},
		Frames: atlas.Frames,
	}

	tintCacheMu.Lock()
	if len(tintCache) >= maxTintCacheSize {
		clear(tintCache)
	}
	tintCache[key] = tintedAtlas
	tintCacheMu.Unlock()

	return tintedAtlas, true
}

// tintRGBA multiplies a premultiplied *image.RGBA by color (0xRRGGBBAA).
func tintRGBA(src *image.RGBA, color core.Color) *image.RGBA {
	bounds := src.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))

	tr := uint32((color >> 24) & 0xff)
	tg := uint32((color >> 16) & 0xff)
	tb := uint32((color >> 8) & 0xff)
	ta := uint32(color & 0xff)
	if color == core.Transparent {
		ta = 0
	}

	// Premultiplied RGB multipliers: (tr * ta) / 255.
	mr := (tr*ta + 127) / 255
	mg := (tg*ta + 127) / 255
	mb := (tb*ta + 127) / 255

	for y := 0; y < h; y++ {
		sOff := y * src.Stride
		dOff := y * dst.Stride
		for x := 0; x < w; x++ {
			sr := uint32(src.Pix[sOff+0])
			sg := uint32(src.Pix[sOff+1])
			sb := uint32(src.Pix[sOff+2])
			sa := uint32(src.Pix[sOff+3])

			da := (sa*ta + 127) / 255
			dr := (sr*mr + 127) / 255
			dg := (sg*mg + 127) / 255
			db := (sb*mb + 127) / 255
			if dr > da {
				dr = da
			}
			if dg > da {
				dg = da
			}
			if db > da {
				db = da
			}

			dst.Pix[dOff+0] = uint8(dr)
			dst.Pix[dOff+1] = uint8(dg)
			dst.Pix[dOff+2] = uint8(db)
			dst.Pix[dOff+3] = uint8(da)
			sOff += 4
			dOff += 4
		}
	}
	return dst
}
