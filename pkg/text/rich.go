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

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	maxRichTagDepth     = 64
	defaultWaveAmp      = float32(3)
	defaultWaveFreq     = float32(4)
	defaultWaveSpeed    = float32(6)
	defaultShakeAmp     = float32(2)
	defaultShakeSpeed   = float32(30)
	defaultRainbowFreq  = float32(0.2)
	defaultRainbowSpeed = float32(1.0)
	defaultRainbowSat   = float32(0.8)
	defaultRainbowVal   = float32(0.8)
	defaultPulseFreq    = float32(1.0)
	defaultPulseAmp     = float32(0.75)
	defaultTableGap     = float32(8)
	maxRichIndentLevel  = 16
	maxRichTableCols    = 32
	fauxItalicShear     = float32(0.22)
	maxTintCacheSize    = 256
)

// RichStyle holds the active visual attributes of a parsed rich text token.
type RichStyle struct {
	// Color is the token's foreground color; 0 means inherit the default color.
	Color core.Color
	// BgColor is the token's background highlight color ([bgcolor=...]); 0 means none.
	BgColor core.Color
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

	// Unexported structural metadata populated by ParseRichWith.
	linkIndex  int   // 1-based index into RichText.Links (0 = not inside a link)
	hasAlign   bool  // true when inside [left], [center], or [right]
	align      Align // per-paragraph alignment when hasAlign is true
	indent     int   // indentation depth from [indent], [ul], or [ol]
	isTableSep bool  // synthetic '\t'/'\n' separator emitted between table cells/rows for PlainText
}

type richTableCell struct {
	startToken int
	endToken   int
	bgColor    core.Color
}

type richTableSpan struct {
	startToken int
	endToken   int
	cols       int
	gap        float32
	hasGap     bool
	indent     int
	hasAlign   bool
	align      Align
	cells      []richTableCell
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
	// tables holds [table=cols]...[/table] spans referencing token ranges in Tokens.
	tables []richTableSpan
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
		a.BgColor == b.BgColor &&
		a.Scale == b.Scale &&
		a.Bold == b.Bold &&
		a.Italic == b.Italic &&
		a.Effects == b.Effects &&
		a.Effect.Kind == b.Effect.Kind &&
		a.Effect.Seed == b.Effect.Seed &&
		a.Effect.Amplitude == b.Effect.Amplitude &&
		a.Effect.Frequency == b.Effect.Frequency &&
		a.Effect.Speed == b.Effect.Speed &&
		a.Effect.Color == b.Effect.Color &&
		a.Effect.Saturation == b.Effect.Saturation &&
		a.Effect.Value == b.Effect.Value &&
		len(a.Effect.Params) == 0 && len(b.Effect.Params) == 0 &&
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
	// SDFFont, SDFBoldFont, SDFItalicFont, and SDFBoldItalicFont optionally supply
	// signed-distance-field fonts for rich text rendering when MeasureRich, DrawRich,
	// or Typewriter.Draw is called with a nil bitmap Font, and provide bold/italic
	// SDF variants for LayoutRichSDF and DrawRichSDF. For a *DynamicSDFFont, pass
	// df.SDFFont().
	SDFFont           *SDFFont
	SDFBoldFont       *SDFFont
	SDFItalicFont     *SDFFont
	SDFBoldItalicFont *SDFFont
	// SDFSize sets the target em size in points when rendering rich text with an
	// SDFFont; 0 uses the font's own Size (multiplied by Options.Scale).
	SDFSize float32
	// SDFPixelScale is the device pixels per point used when resolving SDF glyphs in
	// rich text; 0 defaults to 1.
	SDFPixelScale float32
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
	// SDFFont is the resolved signed-distance-field font for this glyph when laid out
	// via LayoutRichSDF (base or SDFBold/SDFItalic/SDFBoldItalic variant).
	SDFFont *SDFFont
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
	// RuneStart and RuneEnd are the [start, end) rune offsets in RichText.PlainText
	// corresponding to this placement, or -1 for inline icons and synthetic ellipsis glyphs.
	RuneStart int
	RuneEnd   int
	// FauxBold is true when Bold is active without a dedicated BoldFont/BoldItalicFont.
	FauxBold bool
	// FauxItalic is true when Italic is active without a dedicated ItalicFont/BoldItalicFont.
	FauxItalic bool
	// Rotated is true when WritingVerticalRL rotates this glyph 90 degrees clockwise.
	Rotated bool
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
	// Links holds the link spans from the laid-out RichText, matching LinkBounds and LinkAt indices.
	Links []RichLink
	// isPlatform records whether this layout was produced by LayoutRichPlatform.
	isPlatform bool
	// sdfFont is set when this layout was produced by LayoutRichSDF.
	sdfFont       *SDFFont
	sdfPixelScale float32
	// platformBaselineYShift records the Y adjustment for platform text baseline mode.
	platformColor    core.Color
	platformAlpha    float32
	platformEffects  TextEffects
	platformGradient *TextGradient
	// platformRuns holds the runs the platform shapes, in visual order line by line.
	platformRuns []*platformRun
	// bgRects holds [bgcolor=...] and table cell background rectangles drawn behind text.
	bgRects []richBgRect
	// linkRects holds per-line visual bounding rectangles for each link span.
	linkRects []richLinkRect
	// glyphCells holds grapheme-aligned hit-test cells for GlyphAt, CaretAt, and SelectionBounds.
	glyphCells []richGlyphCell
	// plainRuneCount is the rune count of the source RichText.PlainText().
	plainRuneCount int
	// vertical reports whether this layout uses WritingVerticalRL columns.
	vertical bool
	// overflow reports whether any line exceeded MaxWidth or MaxLines before overrun handling.
	overflow bool
}

// --- Markup Parser ---

// ParseRichOptions configures extensible BBCode parsing in ParseRichWith.
type ParseRichOptions struct {
	// CustomEffects maps case-insensitive BBCode tag names to per-glyph effect
	// callbacks invoked through EffectCustom. Built-in tag names take precedence.
	CustomEffects map[string]GlyphEffectFunc
}

type richTagKind uint8

const (
	richTagNone richTagKind = iota
	richTagColor
	richTagBgColor
	richTagScale
	richTagSize
	richTagBold
	richTagItalic
	richTagWave
	richTagShake
	richTagRainbow
	richTagPulse
	richTagCustomEffect
	richTagIcon
	richTagPause
	richTagLink
	richTagOutline
	richTagShadow
	richTagUnderline
	richTagStrike
	richTagLeft
	richTagCenter
	richTagRight
	richTagJustify
	richTagIndent
	richTagUL
	richTagOL
	richTagLI
	richTagTable
	richTagCell
)

type richParseNodeKind uint8

const (
	parseNodeText richParseNodeKind = iota
	parseNodeIcon
	parseNodePause
	parseNodeTag
)

type richParseNode struct {
	kind        richParseNodeKind
	rawOpen     string
	text        string
	tagKind     richTagKind
	customTag   string
	color       core.Color
	bgColor     core.Color
	scale       float32
	effect      GlyphEffect
	effects     TextEffects
	iconName    string
	iconW       float32
	iconH       float32
	pauseSec    float32
	linkID      string
	indentAmt   int
	tableCols   int
	tableGap    float32
	tableHasGap bool
	children    []richParseNode
	closed      bool
}

// ParseRich parses forgiving inline and block rich text markup into a RichText.
//
// Supported tags:
//   - [color=#RRGGBB] / [color=#RRGGBBAA] / [color=gold] ... [/color]
//   - [bgcolor=#RRGGBB] / [bgcolor=yellow] ... [/bgcolor]
//   - [scale=1.25] ... [/scale], [size=1.25] ... [/size]
//   - [b] ... [/b], [i] ... [/i], [u] ... [/u], [s] ... [/s]
//   - [outline=2 color=#000] ... [/outline]
//   - [shadow=1,1 color=#0008] ... [/shadow] (optional blur=N)
//   - [icon=coin] or [icon=coin w=16 h=16]
//   - [wave amp=3 freq=4 speed=6] ... [/wave]
//   - [shake amp=2 speed=30] ... [/shake]
//   - [rainbow freq=0.2 speed=1 sat=0.8 val=0.8] ... [/rainbow]
//   - [pulse freq=1 speed=1 amp=0.75 color=#fff] ... [/pulse]
//   - [pause=0.2]
//   - [link=codex.burn] ... [/link]
//   - [left] ... [/left], [center] ... [/center], [right] ... [/right]
//   - [indent] / [indent=2] ... [/indent]
//   - [ul] / [ol] with [li] ... [/li] (or newline-separated items)
//   - [table=cols] with [cell] ... [/cell]
//   - [[ escapes a literal '['
//
// A link tag adds no text: its span is recorded in RichText.Links with rune offsets into PlainText, the same spans ParseRichLinks returns. Links cannot be nested, so a link that contains another link is dropped together with the inner link, while the text of both stays.
//
// Use ParseRichWith to register custom BBCode effect tags backed by EffectCustom.
//
// Any invalid, unknown, malformed, mismatched, or unclosed markup never errors
// or panics and falls back cleanly to plain text.
func ParseRich(src string) RichText {
	return ParseRichWith(src, ParseRichOptions{})
}

// ParseRichWith parses forgiving inline and block rich text markup using opts.
//
// Registered CustomEffects tags are matched case-insensitively and produce
// EffectCustom tokens with parsed amp/freq/speed/seed/color fields plus any
// additional key=value attributes in GlyphEffect.Params. Unknown, malformed,
// mismatched, or unclosed tags fall back safely to literal text.
func ParseRichWith(src string, opts ParseRichOptions) RichText {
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

	var customEffects map[string]GlyphEffectFunc
	if len(opts.CustomEffects) > 0 {
		customEffects = make(map[string]GlyphEffectFunc, len(opts.CustomEffects))
		for k, fn := range opts.CustomEffects {
			name := strings.ToLower(strings.TrimSpace(k))
			if name != "" && fn != nil {
				customEffects[name] = fn
			}
		}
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
			closeKind, closeCustom, ok := parseClosingTag(strings.TrimSpace(inner[1:]), customEffects)
			if ok && len(stack) > 1 {
				top := stack[len(stack)-1]
				if top.tagKind == closeKind && (closeKind != richTagCustomEffect || top.customTag == closeCustom) {
					done := top
					done.closed = true
					stack = stack[:len(stack)-1]
					parent := stack[len(stack)-1]
					parent.children = append(parent.children, *done)
					i = closeIdx + 1
					continue
				}
			}
			appendText(rawTag)
			i = closeIdx + 1
			continue
		}

		node, selfClosing, ok := parseOpeningTag(inner, rawTag, stack, customEffects)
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
	e.emit(root.children, RichStyle{Scale: 1}, richBlockCtx{})
	return RichText{Tokens: e.tokens, Links: e.links, tables: e.tables}
}

type richBlockCtx struct {
	linkIndex int
	hasAlign  bool
	align     Align
	indent    int
}

// richEmitter flattens the parse tree into tokens and records link spans as rune offsets into the glyph tokens, which are exactly the runes of PlainText.
type richEmitter struct {
	tokens []RichToken
	links  []RichLink
	tables []richTableSpan
	glyphs int
	// dropLinks is non-zero inside a link that contains another link, whose spans are all dropped.
	dropLinks int
}

func (e *richEmitter) glyph(r rune, style RichStyle, ctx richBlockCtx) {
	e.tokens = append(e.tokens, RichToken{
		Kind:      TokenGlyph,
		Rune:      r,
		Style:     style,
		linkIndex: ctx.linkIndex,
		hasAlign:  ctx.hasAlign,
		align:     ctx.align,
		indent:    ctx.indent,
	})
	e.glyphs++
}

func (e *richEmitter) tableSep(r rune, style RichStyle, ctx richBlockCtx) {
	e.tokens = append(e.tokens, RichToken{
		Kind:       TokenGlyph,
		Rune:       r,
		Style:      style,
		hasAlign:   ctx.hasAlign,
		align:      ctx.align,
		indent:     ctx.indent,
		isTableSep: true,
	})
	e.glyphs++
}

func (e *richEmitter) needsLineBreakBefore() bool {
	if len(e.tokens) == 0 {
		return false
	}
	last := e.tokens[len(e.tokens)-1]
	return !(last.Kind == TokenGlyph && last.Rune == '\n')
}

func (e *richEmitter) ensureLineBreakBefore(style RichStyle, ctx richBlockCtx) {
	if e.needsLineBreakBefore() {
		e.glyph('\n', style, ctx)
	}
}

func richNodesStartWithNewline(nodes []richParseNode) bool {
	for _, n := range nodes {
		switch n.kind {
		case parseNodeText:
			if n.text == "" {
				continue
			}
			return n.text[0] == '\n' || n.text[0] == '\r'
		case parseNodeIcon, parseNodePause:
			return false
		case parseNodeTag:
			if !n.closed {
				return false
			}
			if isBlockRichTag(n.tagKind) {
				return true
			}
			if richNodesHaveContent(n.children) {
				return richNodesStartWithNewline(n.children)
			}
		}
	}
	return true
}

func richNodesHaveContent(nodes []richParseNode) bool {
	for _, n := range nodes {
		switch n.kind {
		case parseNodeText:
			if n.text != "" {
				return true
			}
		case parseNodeIcon, parseNodePause:
			return true
		case parseNodeTag:
			if !n.closed || richNodesHaveContent(n.children) {
				return true
			}
		}
	}
	return false
}

func isBlockRichTag(k richTagKind) bool {
	switch k {
	case richTagLeft, richTagCenter, richTagRight, richTagJustify, richTagIndent, richTagUL, richTagOL, richTagTable:
		return true
	default:
		return false
	}
}

func (e *richEmitter) emit(nodes []richParseNode, style RichStyle, ctx richBlockCtx) {
	for idx, n := range nodes {
		switch n.kind {
		case parseNodeText:
			for _, r := range n.text {
				e.glyph(r, style, ctx)
			}
		case parseNodeIcon:
			e.tokens = append(e.tokens, RichToken{
				Kind:       TokenIcon,
				IconName:   n.iconName,
				IconWidth:  n.iconW,
				IconHeight: n.iconH,
				Style:      style,
				linkIndex:  ctx.linkIndex,
				hasAlign:   ctx.hasAlign,
				align:      ctx.align,
				indent:     ctx.indent,
			})
		case parseNodePause:
			e.tokens = append(e.tokens, RichToken{
				Kind:         TokenPause,
				PauseSeconds: n.pauseSec,
				Style:        style,
				linkIndex:    ctx.linkIndex,
				hasAlign:     ctx.hasAlign,
				align:        ctx.align,
				indent:       ctx.indent,
			})
		case parseNodeTag:
			if !n.closed {
				for _, r := range n.rawOpen {
					e.glyph(r, style, ctx)
				}
				e.emit(n.children, style, ctx)
				continue
			}
			childStyle := style
			childCtx := ctx
			switch n.tagKind {
			case richTagColor:
				childStyle.Color = n.color
			case richTagBgColor:
				childStyle.BgColor = n.bgColor
			case richTagScale, richTagSize:
				childStyle.Scale = style.effectiveScale() * n.scale
			case richTagBold:
				childStyle.Bold = true
			case richTagItalic:
				childStyle.Italic = true
			case richTagWave, richTagShake, richTagRainbow, richTagPulse, richTagCustomEffect:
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
				e.emitLink(n, childStyle, childCtx)
				continue
			case richTagLeft, richTagCenter, richTagRight, richTagJustify:
				e.ensureLineBreakBefore(style, ctx)
				childCtx.hasAlign = true
				switch n.tagKind {
				case richTagLeft:
					childCtx.align = AlignLeft
				case richTagCenter:
					childCtx.align = AlignCenter
				case richTagRight:
					childCtx.align = AlignRight
				case richTagJustify:
					childCtx.align = AlignJustify
				}
				e.emit(n.children, childStyle, childCtx)
				if idx+1 < len(nodes) && richNodesHaveContent(nodes[idx+1:]) && !richNodesStartWithNewline(nodes[idx+1:]) && e.needsLineBreakBefore() {
					e.glyph('\n', style, ctx)
				}
				continue
			case richTagIndent:
				e.ensureLineBreakBefore(style, ctx)
				nextIndent := ctx.indent + n.indentAmt
				if nextIndent > maxRichIndentLevel {
					nextIndent = maxRichIndentLevel
				}
				childCtx.indent = nextIndent
				e.emit(n.children, childStyle, childCtx)
				if idx+1 < len(nodes) && richNodesHaveContent(nodes[idx+1:]) && !richNodesStartWithNewline(nodes[idx+1:]) && e.needsLineBreakBefore() {
					e.glyph('\n', style, ctx)
				}
				continue
			case richTagUL, richTagOL:
				e.emitList(n, style, ctx, n.tagKind == richTagOL)
				if idx+1 < len(nodes) && richNodesHaveContent(nodes[idx+1:]) && !richNodesStartWithNewline(nodes[idx+1:]) && e.needsLineBreakBefore() {
					e.glyph('\n', style, ctx)
				}
				continue
			case richTagTable:
				e.emitTable(n, style, ctx)
				if idx+1 < len(nodes) && richNodesHaveContent(nodes[idx+1:]) && !richNodesStartWithNewline(nodes[idx+1:]) && e.needsLineBreakBefore() {
					e.glyph('\n', style, ctx)
				}
				continue
			}
			e.emit(n.children, childStyle, childCtx)
		}
	}
}

func (e *richEmitter) emitList(n richParseNode, style RichStyle, ctx richBlockCtx, ordered bool) {
	e.ensureLineBreakBefore(style, ctx)
	listCtx := ctx
	if listCtx.indent < maxRichIndentLevel {
		listCtx.indent++
	}
	hasLI := false
	for _, ch := range n.children {
		if ch.kind == parseNodeTag && ch.closed && ch.tagKind == richTagLI {
			hasLI = true
			break
		}
	}
	writeMarker := func(itemNum int) {
		prefix := "• "
		if ordered {
			prefix = strconv.Itoa(itemNum) + ". "
		}
		for _, r := range prefix {
			e.glyph(r, style, listCtx)
		}
	}
	if hasLI {
		itemNum := 0
		for _, ch := range n.children {
			if ch.kind == parseNodeText && strings.TrimSpace(ch.text) == "" {
				continue
			}
			if ch.kind == parseNodeTag && ch.closed && ch.tagKind == richTagLI {
				itemNum++
				if itemNum > 1 {
					e.ensureLineBreakBefore(style, listCtx)
				}
				writeMarker(itemNum)
				e.emit(ch.children, style, listCtx)
				continue
			}
			e.emit([]richParseNode{ch}, style, listCtx)
		}
		return
	}

	// Godot-style newline-separated list items when no explicit [li] children are used.
	lines := splitParseNodesByNewline(n.children)
	// Trim leading and trailing empty lines inside [ul]\n...\n[/ul].
	for len(lines) > 0 && !richNodesHaveContent(lines[0]) {
		lines = lines[1:]
	}
	for len(lines) > 0 && !richNodesHaveContent(lines[len(lines)-1]) {
		lines = lines[:len(lines)-1]
	}
	itemNum := 0
	for _, lineNodes := range lines {
		itemNum++
		if itemNum > 1 {
			e.ensureLineBreakBefore(style, listCtx)
		}
		writeMarker(itemNum)
		e.emit(lineNodes, style, listCtx)
	}
}

func splitParseNodesByNewline(nodes []richParseNode) [][]richParseNode {
	var lines [][]richParseNode
	var cur []richParseNode
	for _, n := range nodes {
		if n.kind == parseNodeText {
			parts := strings.Split(strings.ReplaceAll(n.text, "\r\n", "\n"), "\n")
			for pi, part := range parts {
				if part != "" {
					cur = append(cur, richParseNode{kind: parseNodeText, text: part})
				}
				if pi+1 < len(parts) {
					lines = append(lines, cur)
					cur = nil
				}
			}
			continue
		}
		cur = append(cur, n)
	}
	lines = append(lines, cur)
	return lines
}

func (e *richEmitter) emitTable(n richParseNode, style RichStyle, ctx richBlockCtx) {
	var cellNodes []richParseNode
	for _, ch := range n.children {
		if ch.kind == parseNodeTag && ch.closed && ch.tagKind == richTagCell {
			cellNodes = append(cellNodes, ch)
		}
	}
	if len(cellNodes) == 0 {
		e.emit(n.children, style, ctx)
		return
	}
	e.ensureLineBreakBefore(style, ctx)
	tableStart := len(e.tokens)
	cells := make([]richTableCell, 0, len(cellNodes))
	cellCtx := ctx
	cellCtx.indent = 0
	cellCtx.hasAlign = false

	for ci, cn := range cellNodes {
		if ci > 0 {
			if ci%n.tableCols == 0 {
				e.tableSep('\n', style, ctx)
			} else {
				e.tableSep('\t', style, ctx)
			}
		}
		cellStart := len(e.tokens)
		e.emit(cn.children, style, cellCtx)
		cellEnd := len(e.tokens)
		cells = append(cells, richTableCell{
			startToken: cellStart,
			endToken:   cellEnd,
			bgColor:    cn.bgColor,
		})
	}
	tableEnd := len(e.tokens)
	e.tables = append(e.tables, richTableSpan{
		startToken: tableStart,
		endToken:   tableEnd,
		cols:       n.tableCols,
		gap:        n.tableGap,
		hasGap:     n.tableHasGap,
		indent:     ctx.indent,
		hasAlign:   ctx.hasAlign,
		align:      ctx.align,
		cells:      cells,
	})
}

func (e *richEmitter) emitLink(n richParseNode, style RichStyle, ctx richBlockCtx) {
	if e.dropLinks > 0 || richNodesHaveLink(n.children) {
		e.dropLinks++
		e.emit(n.children, style, ctx)
		e.dropLinks--
		return
	}
	start := e.glyphs
	linkIdx := len(e.links)
	e.links = append(e.links, RichLink{ID: n.linkID, Start: start})
	linkCtx := ctx
	linkCtx.linkIndex = linkIdx + 1
	e.emit(n.children, style, linkCtx)
	e.links[linkIdx].End = e.glyphs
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

func parseClosingTag(name string, customEffects map[string]GlyphEffectFunc) (richTagKind, string, bool) {
	lower := strings.ToLower(name)
	switch lower {
	case "color":
		return richTagColor, "", true
	case "bgcolor":
		return richTagBgColor, "", true
	case "scale":
		return richTagScale, "", true
	case "size":
		return richTagSize, "", true
	case "b":
		return richTagBold, "", true
	case "i":
		return richTagItalic, "", true
	case "wave":
		return richTagWave, "", true
	case "shake":
		return richTagShake, "", true
	case "rainbow":
		return richTagRainbow, "", true
	case "pulse":
		return richTagPulse, "", true
	case "link":
		return richTagLink, "", true
	case "outline":
		return richTagOutline, "", true
	case "shadow":
		return richTagShadow, "", true
	case "u":
		return richTagUnderline, "", true
	case "s":
		return richTagStrike, "", true
	case "left":
		return richTagLeft, "", true
	case "center":
		return richTagCenter, "", true
	case "right":
		return richTagRight, "", true
	case "justify":
		return richTagJustify, "", true
	case "indent":
		return richTagIndent, "", true
	case "ul":
		return richTagUL, "", true
	case "ol":
		return richTagOL, "", true
	case "li":
		return richTagLI, "", true
	case "table":
		return richTagTable, "", true
	case "cell":
		return richTagCell, "", true
	default:
		if len(customEffects) > 0 {
			if _, ok := customEffects[lower]; ok {
				return richTagCustomEffect, lower, true
			}
		}
		return richTagNone, "", false
	}
}

func stackHasTag(stack []*richParseNode, kinds ...richTagKind) bool {
	for i := len(stack) - 1; i >= 1; i-- {
		for _, k := range kinds {
			if stack[i].tagKind == k {
				return true
			}
		}
	}
	return false
}

func parseOpeningTag(inner, rawTag string, stack []*richParseNode, customEffects map[string]GlyphEffectFunc) (node richParseNode, selfClosing bool, ok bool) {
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

	case "bgcolor":
		if !hasPrimary || primaryVal == "" || len(rest) > 0 {
			return richParseNode{}, false, false
		}
		col, valid := parseRichColor(primaryVal)
		if !valid {
			return richParseNode{}, false, false
		}
		return richParseNode{kind: parseNodeTag, rawOpen: rawTag, tagKind: richTagBgColor, bgColor: col}, false, true

	case "left", "center", "right", "justify":
		if hasPrimary || len(rest) > 0 {
			return richParseNode{}, false, false
		}
		kind := richTagLeft
		switch tagName {
		case "center":
			kind = richTagCenter
		case "right":
			kind = richTagRight
		case "justify":
			kind = richTagJustify
		}
		return richParseNode{kind: parseNodeTag, rawOpen: rawTag, tagKind: kind}, false, true

	case "indent":
		if len(rest) > 0 {
			return richParseNode{}, false, false
		}
		amt := 1
		if hasPrimary {
			if primaryVal == "" {
				return richParseNode{}, false, false
			}
			v, err := strconv.Atoi(primaryVal)
			if err != nil || v <= 0 || v > maxRichIndentLevel {
				return richParseNode{}, false, false
			}
			amt = v
		}
		return richParseNode{kind: parseNodeTag, rawOpen: rawTag, tagKind: richTagIndent, indentAmt: amt}, false, true

	case "ul":
		if hasPrimary || len(rest) > 0 {
			return richParseNode{}, false, false
		}
		return richParseNode{kind: parseNodeTag, rawOpen: rawTag, tagKind: richTagUL}, false, true

	case "ol":
		if hasPrimary || len(rest) > 0 {
			return richParseNode{}, false, false
		}
		return richParseNode{kind: parseNodeTag, rawOpen: rawTag, tagKind: richTagOL}, false, true

	case "li":
		if hasPrimary || len(rest) > 0 || !stackHasTag(stack, richTagUL, richTagOL) {
			return richParseNode{}, false, false
		}
		return richParseNode{kind: parseNodeTag, rawOpen: rawTag, tagKind: richTagLI}, false, true

	case "table":
		if !hasPrimary || primaryVal == "" || stackHasTag(stack, richTagTable) {
			return richParseNode{}, false, false
		}
		cols, err := strconv.Atoi(primaryVal)
		if err != nil || cols <= 0 || cols > maxRichTableCols {
			return richParseNode{}, false, false
		}
		var gap float32
		seenGap := false
		for _, attr := range rest {
			k, v, eq := strings.Cut(attr, "=")
			if !eq || v == "" {
				return richParseNode{}, false, false
			}
			switch strings.ToLower(k) {
			case "gap":
				if seenGap {
					return richParseNode{}, false, false
				}
				gv, valid := parseNonNegativeFloat32(v)
				if !valid {
					return richParseNode{}, false, false
				}
				gap = gv
				seenGap = true
			default:
				return richParseNode{}, false, false
			}
		}
		return richParseNode{kind: parseNodeTag, rawOpen: rawTag, tagKind: richTagTable, tableCols: cols, tableGap: gap, tableHasGap: seenGap}, false, true

	case "cell":
		if hasPrimary || !stackHasTag(stack, richTagTable) {
			return richParseNode{}, false, false
		}
		var bg core.Color
		seenBg := false
		for _, attr := range rest {
			k, v, eq := strings.Cut(attr, "=")
			if !eq || v == "" {
				return richParseNode{}, false, false
			}
			switch strings.ToLower(k) {
			case "bgcolor":
				if seenBg {
					return richParseNode{}, false, false
				}
				c, valid := parseRichColor(v)
				if !valid {
					return richParseNode{}, false, false
				}
				bg = c
				seenBg = true
			default:
				return richParseNode{}, false, false
			}
		}
		return richParseNode{kind: parseNodeTag, rawOpen: rawTag, tagKind: richTagCell, bgColor: bg}, false, true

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

	case "rainbow":
		if hasPrimary {
			return richParseNode{}, false, false
		}
		eff := GlyphEffect{
			Kind:       EffectRainbow,
			Frequency:  defaultRainbowFreq,
			Speed:      defaultRainbowSpeed,
			Saturation: defaultRainbowSat,
			Value:      defaultRainbowVal,
		}
		for _, attr := range rest {
			k, v, eq := strings.Cut(attr, "=")
			if !eq || v == "" {
				return richParseNode{}, false, false
			}
			switch strings.ToLower(k) {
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
			case "sat", "saturation":
				fv, valid := parseNonNegativeFloat32(v)
				if !valid || fv > 1 {
					return richParseNode{}, false, false
				}
				eff.Saturation = fv
			case "val", "value":
				fv, valid := parseNonNegativeFloat32(v)
				if !valid || fv > 1 {
					return richParseNode{}, false, false
				}
				eff.Value = fv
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
		return richParseNode{kind: parseNodeTag, rawOpen: rawTag, tagKind: richTagRainbow, effect: eff}, false, true

	case "pulse":
		if hasPrimary {
			return richParseNode{}, false, false
		}
		eff := GlyphEffect{
			Kind:      EffectPulse,
			Frequency: defaultPulseFreq,
			Speed:     1,
			Amplitude: defaultPulseAmp,
		}
		for _, attr := range rest {
			k, v, eq := strings.Cut(attr, "=")
			if !eq || v == "" {
				return richParseNode{}, false, false
			}
			switch strings.ToLower(k) {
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
			case "amp", "amplitude":
				fv, valid := parseNonNegativeFloat32(v)
				if !valid || fv > 1 {
					return richParseNode{}, false, false
				}
				eff.Amplitude = fv
			case "color":
				c, valid := parseRichColor(v)
				if !valid {
					return richParseNode{}, false, false
				}
				eff.Color = c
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
		return richParseNode{kind: parseNodeTag, rawOpen: rawTag, tagKind: richTagPulse, effect: eff}, false, true

	default:
		if fn, ok := customEffects[tagName]; ok && fn != nil {
			eff := GlyphEffect{
				Kind:   EffectCustom,
				Custom: fn,
			}
			if hasPrimary {
				if primaryVal == "" {
					return richParseNode{}, false, false
				}
				eff.Params = map[string]string{"": primaryVal}
			}
			for _, attr := range rest {
				k, v, eq := strings.Cut(attr, "=")
				if !eq || v == "" {
					return richParseNode{}, false, false
				}
				kl := strings.ToLower(k)
				switch kl {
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
				case "color":
					c, valid := parseRichColor(v)
					if !valid {
						return richParseNode{}, false, false
					}
					eff.Color = c
				default:
					if eff.Params == nil {
						eff.Params = make(map[string]string)
					}
					eff.Params[kl] = v
				}
			}
			return richParseNode{
				kind:      parseNodeTag,
				rawOpen:   rawTag,
				tagKind:   richTagCustomEffect,
				customTag: tagName,
				effect:    eff,
			}, false, true
		}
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
	if c, err := csscolor.Parse(s); err == nil && c != 0 {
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
	origTokIdx int  // original index in RichText.Tokens
	runeStart  int  // zero-based rune offset in RichText.PlainText (-1 for icons/ellipsis)
	linkIndex  int  // zero-based index into RichText.Links (-1 when not in a link)
	sepBefore  bool // true when a table separator preceded this token (blocks grapheme merging)
	isEllipsis bool // keeps synthetic ellipsis tokens separate from the last text cluster in RTL reordering
	ligated    bool // an alef that the lam before it draws as a lam-alef ligature in a bitmap layout; it draws nothing
	rtl        bool // true when this token sits at an odd BiDi embedding level
}

func indexRichTokens(rt RichText) (items []indexedRichToken, totalUnits int, plainRuneCount int) {
	items = make([]indexedRichToken, 0, len(rt.Tokens))
	runePos := 0
	pendingSep := false
	findLink := func(tok RichToken, rPos int) int {
		if tok.linkIndex > 0 && tok.linkIndex <= len(rt.Links) {
			return tok.linkIndex - 1
		}
		if tok.Kind == TokenGlyph && len(rt.Links) > 0 {
			for li, lnk := range rt.Links {
				if rPos >= lnk.Start && rPos < lnk.End {
					return li
				}
			}
		}
		return -1
	}
	for i := 0; i < len(rt.Tokens); i++ {
		tok := rt.Tokens[i]
		if tok.Kind == TokenPause {
			continue
		}
		if tok.Kind == TokenGlyph {
			rPos := runePos
			runePos++
			if tok.isTableSep {
				pendingSep = true
				continue
			}
			if tok.Rune == '\r' {
				if i+1 < len(rt.Tokens) && rt.Tokens[i+1].Kind == TokenGlyph && rt.Tokens[i+1].Rune == '\n' {
					continue
				}
				tok.Rune = '\n'
			}
			if tok.Rune == '\n' {
				items = append(items, indexedRichToken{
					token:      tok,
					index:      -1,
					origTokIdx: i,
					runeStart:  rPos,
					linkIndex:  -1,
					sepBefore:  pendingSep,
				})
				pendingSep = false
				continue
			}
			items = append(items, indexedRichToken{
				token:      tok,
				index:      -1,
				origTokIdx: i,
				runeStart:  rPos,
				linkIndex:  findLink(tok, rPos),
				sepBefore:  pendingSep,
			})
			pendingSep = false
			continue
		}
		items = append(items, indexedRichToken{
			token:      tok,
			index:      -1,
			origTokIdx: i,
			runeStart:  -1,
			linkIndex:  findLink(tok, runePos),
			sepBefore:  pendingSep,
		})
		pendingSep = false
	}
	assignGraphemeIndices(items, &totalUnits)
	return items, totalUnits, runePos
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
			if i > start && items[i].sepBefore {
				break
			}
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

type richBlock struct {
	items []indexedRichToken
	table *richTableSpan
	cells [][]indexedRichToken
}

func splitRichBlocks(items []indexedRichToken, tables []richTableSpan) []richBlock {
	if len(tables) == 0 {
		return []richBlock{{items: items}}
	}
	var blocks []richBlock
	pos := 0
	for ti := range tables {
		tbl := &tables[ti]
		beforeStart := pos
		for pos < len(items) && items[pos].origTokIdx < tbl.startToken {
			pos++
		}
		before := items[beforeStart:pos]
		// Trim a single synthetic separator newline right before the table.
		if len(before) > 0 && before[len(before)-1].token.Kind == TokenGlyph && before[len(before)-1].token.Rune == '\n' {
			before = before[:len(before)-1]
		}
		if len(before) > 0 {
			blocks = append(blocks, richBlock{items: before})
		}

		tableStartPos := pos
		for pos < len(items) && items[pos].origTokIdx < tbl.endToken {
			pos++
		}
		tableItems := items[tableStartPos:pos]
		cells := make([][]indexedRichToken, len(tbl.cells))
		ciPos := 0
		for ci, c := range tbl.cells {
			for ciPos < len(tableItems) && tableItems[ciPos].origTokIdx < c.startToken {
				ciPos++
			}
			cellStartPos := ciPos
			for ciPos < len(tableItems) && tableItems[ciPos].origTokIdx < c.endToken {
				ciPos++
			}
			cells[ci] = tableItems[cellStartPos:ciPos]
		}
		blocks = append(blocks, richBlock{table: tbl, cells: cells})

		// Trim a single separator newline immediately after the table.
		if pos < len(items) && items[pos].token.Kind == TokenGlyph && items[pos].token.Rune == '\n' {
			pos++
		}
	}
	if pos < len(items) {
		blocks = append(blocks, richBlock{items: items[pos:]})
	}
	return blocks
}

func computeTableColumnWidths(colNat []float32, availW, gap float32) []float32 {
	cols := len(colNat)
	colW := make([]float32, cols)
	if cols == 0 {
		return colW
	}
	if availW <= 0 {
		copy(colW, colNat)
		return colW
	}
	availCols := availW - gap*float32(cols-1)
	if availCols < float32(cols) {
		availCols = float32(cols)
	}
	var totalNat float32
	for _, w := range colNat {
		totalNat += w
	}
	if totalNat <= availCols {
		copy(colW, colNat)
		return colW
	}
	share := availCols / float32(cols)
	rem := availCols
	var wideNat float32
	for c, w := range colNat {
		if w <= share {
			colW[c] = w
			rem -= w
		} else {
			wideNat += w
		}
	}
	if wideNat > 0 && rem > 0 {
		for c, w := range colNat {
			if w > share {
				colW[c] = rem * (w / wideNat)
				if colW[c] < 1 {
					colW[c] = 1
				}
			}
		}
	}
	return colW
}

func effectiveIndentPx(indent int, indentStep, maxWidth float32) float32 {
	if indent <= 0 || indentStep <= 0 {
		return 0
	}
	px := float32(indent) * indentStep
	if maxWidth > 0 && px > maxWidth*0.75 {
		px = maxWidth * 0.75
	}
	return px
}

func offsetRichLayoutInto(dst *RichLayout, src RichLayout, dx, dy float32) {
	baseLine := len(dst.Lines)
	for _, ln := range src.Lines {
		ln.Index = baseLine + ln.Index
		ln.X += dx
		ln.Y += dy
		dst.Lines = append(dst.Lines, ln)
	}
	basePlacement := len(dst.Placements)
	for _, p := range src.Placements {
		p.X += dx
		p.Y += dy
		p.BaselineY += dy
		p.Line += baseLine
		dst.Placements = append(dst.Placements, p)
	}
	for _, run := range src.platformRuns {
		run.x += dx
		run.baselineY += dy
		for i := range run.clusters {
			if run.clusters[i].placement >= 0 {
				run.clusters[i].placement += basePlacement
			}
		}
		dst.platformRuns = append(dst.platformRuns, run)
	}
	for _, bg := range src.bgRects {
		bg.x += dx
		bg.y += dy
		dst.bgRects = append(dst.bgRects, bg)
	}
	for _, lr := range src.linkRects {
		lr.line += baseLine
		lr.bounds.Origin.X += core.Points(dx)
		lr.bounds.Origin.Y += core.Points(dy)
		dst.linkRects = append(dst.linkRects, lr)
	}
	for _, gc := range src.glyphCells {
		gc.line += baseLine
		gc.bounds.Origin.X += core.Points(dx)
		gc.bounds.Origin.Y += core.Points(dy)
		dst.glyphCells = append(dst.glyphCells, gc)
	}
}

func tableAutoDirection(cells [][]indexedRichToken) l10n.Direction {
	var runes []rune
	for _, cell := range cells {
		if len(cell) == 0 {
			continue
		}
		runes = append(runes, richRunes(cell)...)
	}
	if len(runes) == 0 {
		return l10n.DirLTR
	}
	return l10n.TextDirection(string(runes))
}

// reorderRichLine puts one wrapped line of tokens in visual order under its paragraph's resolved base direction. The bidirectional levels come from l10n.VisualRuneOrder over the line's runes (an inline icon counts as U+FFFC, a neutral), so each token keeps its own style and reveal index even when the line repeats a letter, and a paired bracket at a right-to-left level draws mirrored as VisualOrder does. Tokens of one grapheme cluster stay together in logical order.
func reorderRichLine(line []indexedRichToken, base l10n.Direction) []indexedRichToken {
	if len(line) == 0 {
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
	levels := l10n.BidiLevels(logical, base)
	if len(line) == 1 {
		out := []indexedRichToken{line[0]}
		if len(levels) > 0 {
			out[0].rtl = levels[0]%2 == 1
		}
		return out
	}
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
			if k < len(levels) {
				it.rtl = levels[k]%2 == 1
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
			runeStart:  -1,
			linkIndex:  -1,
			isEllipsis: true,
		}
	}
	return out
}

type wrappedRichLine struct {
	tokens    []indexedRichToken
	autoDir   l10n.Direction
	hasAlign  bool
	align     Align
	indent    int
	softBreak bool
}

func layoutRichLines(items []indexedRichToken, opts LineLayoutOptions, indentStep float32, measure func([]indexedRichToken) float32) ([]wrappedRichLine, bool) {
	if len(items) == 0 {
		return nil, false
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
	overflow := false
	for _, para := range paragraphs {
		paraDir := l10n.TextDirection(string(richRunes(para)))
		var hasAlign bool
		var paraAlign Align
		var paraIndent int
		if len(para) > 0 {
			hasAlign = para[0].token.hasAlign
			paraAlign = para[0].token.align
			paraIndent = para[0].token.indent
		}
		if len(para) == 0 {
			lines = append(lines, wrappedRichLine{autoDir: paraDir, hasAlign: hasAlign, align: paraAlign, indent: paraIndent})
			continue
		}
		indentPx := effectiveIndentPx(paraIndent, indentStep, opts.MaxWidth)
		wrapW := opts.MaxWidth
		if wrapW > 0 {
			wrapW = max(1, opts.MaxWidth-indentPx)
		}
		if wrapW <= 0 || effectiveWrap == WrapNone {
			vis := visibleRichLine(para, false)
			if wrapW > 0 && measure(vis) > wrapW {
				overflow = true
			}
			lines = append(lines, wrappedRichLine{
				tokens:   vis,
				autoDir:  paraDir,
				hasAlign: hasAlign,
				align:    paraAlign,
				indent:   paraIndent,
			})
			continue
		}
		var wrapped [][]indexedRichToken
		var wrappedSoft []bool
		if effectiveWrap == WrapArbitrary {
			wrapped = wrapRichArbitrary(para, wrapW, measure)
			wrappedSoft = make([]bool, len(wrapped))
			for i := 0; i < len(wrapped)-1; i++ {
				wrappedSoft[i] = true
			}
		} else {
			var paraOver bool
			wrapped, wrappedSoft, paraOver = wrapRichParagraphUAX14(para, wrapW, effectiveWrap, opts.LineBreak, measure)
			if paraOver {
				overflow = true
			}
		}
		for i, ln := range wrapped {
			sb := false
			if i < len(wrappedSoft) {
				sb = wrappedSoft[i]
			}
			lines = append(lines, wrappedRichLine{
				tokens:    ln,
				autoDir:   paraDir,
				hasAlign:  hasAlign,
				align:     paraAlign,
				indent:    paraIndent,
				softBreak: sb,
			})
		}
	}

	hadMoreLines := false
	if opts.MaxLines > 0 && len(lines) > opts.MaxLines {
		lines = lines[:opts.MaxLines]
		hadMoreLines = true
		overflow = true
	}

	if opts.Overrun != OverrunNone {
		if hadMoreLines && (opts.Overrun == OverrunEllipsis || opts.Overrun == OverrunWordEllipsis) {
			lastIdx := len(lines) - 1
			lineMaxW := opts.MaxWidth
			if lineMaxW > 0 {
				lineMaxW = max(1, lineMaxW-effectiveIndentPx(lines[lastIdx].indent, indentStep, opts.MaxWidth))
			}
			lines[lastIdx].tokens = ellipsizeRichLine(lines[lastIdx].tokens, lineMaxW, opts.Overrun, opts.LineBreak, ellipsis, true, measure)
			lines[lastIdx].softBreak = false
		}
		if opts.MaxWidth > 0 {
			for i := range lines {
				lineMaxW := max(1, opts.MaxWidth-effectiveIndentPx(lines[i].indent, indentStep, opts.MaxWidth))
				if measure(lines[i].tokens) > lineMaxW {
					overflow = true
					if opts.Overrun == OverrunClip {
						lines[i].tokens = clipRichLine(lines[i].tokens, lineMaxW, measure)
					} else {
						lines[i].tokens = ellipsizeRichLine(lines[i].tokens, lineMaxW, opts.Overrun, opts.LineBreak, ellipsis, false, measure)
					}
					lines[i].softBreak = false
				}
			}
		}
	}
	if opts.MaxWidth > 0 {
		for i := range lines {
			lineMaxW := max(1, opts.MaxWidth-effectiveIndentPx(lines[i].indent, indentStep, opts.MaxWidth))
			if measure(lines[i].tokens) > lineMaxW {
				overflow = true
			}
		}
	}
	return lines, overflow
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
			lines = append(lines, trimRightRichSpace(cur))
			if len(cl) == 1 && isRichSpace(cl[0].token) {
				cur = nil
			} else {
				cur = append([]indexedRichToken(nil), cl...)
			}
		}
	}
	if len(cur) > 0 || len(lines) == 0 {
		lines = append(lines, cur)
	}
	return lines
}

func wrapRichParagraphUAX14(para []indexedRichToken, maxWidth float32, wrap Wrap, style LineBreakStyle, measure func([]indexedRichToken) float32) ([][]indexedRichToken, []bool, bool) {
	runes := richRunes(para)
	segs := segmentRunes(runes, style)
	if len(segs) == 0 {
		return [][]indexedRichToken{nil}, []bool{false}, false
	}

	var lines [][]indexedRichToken
	var softBreaks []bool
	var curRaw []indexedRichToken
	overflow := false
	isFirstLine := true

	flushLine := func(softBreak bool) {
		vis := visibleRichLine(curRaw, softBreak)
		lines = append(lines, vis)
		softBreaks = append(softBreaks, softBreak)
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
		if segFits {
			curRaw = append([]indexedRichToken(nil), segItems...)
		} else if wrap == WrapWord {
			overflow = true
			curRaw = append([]indexedRichToken(nil), segItems...)
		} else {
			trimmed := trimRightRichSpace(segItems)
			trailing := segItems[len(trimmed):]
			pieces := splitRichWordByCluster(trimmed, maxWidth, measure)
			for i := 0; i < len(pieces)-1; i++ {
				lines = append(lines, pieces[i])
				softBreaks = append(softBreaks, true)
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
			softBreaks = append(softBreaks, false)
		}
	}
	if len(softBreaks) > 0 {
		softBreaks[len(softBreaks)-1] = false
	}
	return lines, softBreaks, overflow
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
// When font is nil and opts.SDFFont is set, signed-distance-field rich layout is measured.
func MeasureRich(font *Font, rt RichText, opts RichOptions) core.Size {
	if font == nil && opts.SDFFont != nil {
		return LayoutRichSDF(opts.SDFFont, rt, opts).Size
	}
	return LayoutRich(font, rt, opts).Size
}

// LayoutRich computes line wrapping, alignment, and per-glyph/per-icon placements
// for rt using bitmap font and opts.
//
// Inline icons are measured and wrapped identically to glyphs using their
// resolved advance width, and aligned to each line's baseline.
func LayoutRich(font *Font, rt RichText, opts RichOptions) RichLayout {
	if font == nil || len(rt.Tokens) == 0 || !finite32(opts.Scale) || opts.Scale < 0 {
		return RichLayout{}
	}
	baseScale := resolveScale(opts.Scale)
	maxW := sanitizeNonNegFinite32(opts.MaxWidth)
	maxH := sanitizeNonNegFinite32(opts.MaxHeight)
	baseSpacing := opts.LineSpacing
	if !finite32(baseSpacing) {
		baseSpacing = 0
	}
	baseTC := tabConfig{tabWidth: opts.TabWidth, tabStops: opts.TabStops}

	if opts.FitToBox && (maxW > 0 || maxH > 0) {
		bestScale := fitBoxScale(baseScale, opts.MinScale, func(candScale float32) bool {
			ratio := candScale / baseScale
			probeOpts := opts
			probeOpts.Scale = candScale
			probeOpts.LineSpacing = baseSpacing * ratio
			probeOpts.FitToBox = false
			probeOpts.Overrun = OverrunNone
			candTC := baseTC.scaled(ratio)
			probeOpts.TabWidth = candTC.tabWidth
			probeOpts.TabStops = candTC.tabStops
			sub := layoutRichResolved(font, rt, probeOpts)
			if sub.overflow {
				return false
			}
			if maxW > 0 && float32(sub.Size.Width) > maxW+1e-3 {
				return false
			}
			if maxH > 0 && float32(sub.Size.Height) > maxH+1e-3 {
				return false
			}
			return true
		})
		ratio := bestScale / baseScale
		finalOpts := opts
		finalOpts.Scale = bestScale
		finalOpts.LineSpacing = baseSpacing * ratio
		finalOpts.FitToBox = false
		scaledTC := baseTC.scaled(ratio)
		finalOpts.TabWidth = scaledTC.tabWidth
		finalOpts.TabStops = scaledTC.tabStops
		return layoutRichResolved(font, rt, finalOpts)
	}
	return layoutRichResolved(font, rt, opts)
}

func layoutRichResolved(font *Font, rt RichText, opts RichOptions) RichLayout {
	items, totalUnits, plainRuneCount := indexRichTokens(rt)
	var links []RichLink
	if len(rt.Links) > 0 {
		links = append([]RichLink(nil), rt.Links...)
	}
	if len(items) == 0 {
		return RichLayout{TotalUnits: totalUnits, Links: links, plainRuneCount: plainRuneCount}
	}

	baseScale := resolveScale(opts.Scale)
	indentStep := font.LineHeight * 1.5 * baseScale
	if indentStep <= 0 {
		indentStep = 24 * baseScale
	}
	dir := opts.Direction
	if dir == DirectionAuto && opts.Options.Direction != DirectionAuto {
		dir = opts.Options.Direction
	}

	blocks := splitRichBlocks(items, rt.tables)
	if len(blocks) == 1 && blocks[0].table == nil {
		layout := layoutRichItemsBitmap(font, blocks[0].items, opts, baseScale, indentStep, dir)
		layout.TotalUnits = totalUnits
		layout.Links = links
		layout.plainRuneCount = plainRuneCount
		return layout
	}

	baseLineH := font.LineHeight * baseScale
	layout := RichLayout{
		TotalUnits:     totalUnits,
		Links:          links,
		plainRuneCount: plainRuneCount,
	}
	var curY float32
	var maxW float32
	usedLines := 0

	for bi, blk := range blocks {
		if opts.MaxLines > 0 && usedLines >= opts.MaxLines {
			layout.overflow = true
			break
		}
		if bi > 0 {
			curY += opts.LineSpacing
		}
		if blk.table == nil {
			subOpts := opts
			if opts.MaxLines > 0 {
				subOpts.MaxLines = opts.MaxLines - usedLines
			}
			sub := layoutRichItemsBitmap(font, blk.items, subOpts, baseScale, indentStep, dir)
			if sub.overflow {
				layout.overflow = true
			}
			offsetRichLayoutInto(&layout, sub, 0, curY)
			usedLines += len(sub.Lines)
			if float32(sub.Size.Width) > maxW {
				maxW = float32(sub.Size.Width)
			}
			curY += float32(sub.Size.Height)
			continue
		}

		tbl := blk.table
		cols := tbl.cols
		gap := defaultTableGap * baseScale
		if tbl.hasGap {
			gap = tbl.gap * baseScale
		}
		indentPx := effectiveIndentPx(tbl.indent, indentStep, opts.MaxWidth)
		availW := opts.MaxWidth
		if availW > 0 {
			availW = max(1, opts.MaxWidth-indentPx)
		}

		colNat := make([]float32, cols)
		natOpts := opts
		natOpts.MaxWidth = 0
		natOpts.Wrap = WrapNone
		natOpts.MaxLines = 0
		natOpts.Overrun = OverrunNone
		for ci, cellItems := range blk.cells {
			if len(cellItems) == 0 {
				continue
			}
			sub := layoutRichItemsBitmap(font, cellItems, natOpts, baseScale, indentStep, dir)
			c := ci % cols
			if float32(sub.Size.Width) > colNat[c] {
				colNat[c] = float32(sub.Size.Width)
			}
		}

		colW := computeTableColumnWidths(colNat, availW, gap)
		var tableW float32
		for c := 0; c < cols; c++ {
			tableW += colW[c]
		}
		if cols > 1 {
			tableW += gap * float32(cols-1)
		}
		tableAlign := opts.Align
		if tbl.hasAlign {
			tableAlign = tbl.align
		}
		if tableAlign == AlignJustify {
			tableAlign = AlignStart
		}
		tableDir := resolveBaseDirection(dir, tableAutoDirection(blk.cells))
		tableOriginX := indentPx + alignedX(0, tableW, availW, resolveAlign(tableAlign, tableDir))
		if tableDir == l10n.DirRTL && opts.MaxWidth > 0 {
			tableOriginX = alignedX(0, tableW, availW, resolveAlign(tableAlign, tableDir))
		}
		colX := make([]float32, cols)
		if tableDir == l10n.DirRTL {
			x := tableOriginX + tableW
			for c := 0; c < cols; c++ {
				x -= colW[c]
				colX[c] = x
				x -= gap
			}
		} else {
			x := tableOriginX
			for c := 0; c < cols; c++ {
				colX[c] = x
				x += colW[c] + gap
			}
		}
		if indentPx+tableW > maxW {
			maxW = indentPx + tableW
		}

		rows := (len(blk.cells) + cols - 1) / cols
		for r := 0; r < rows; r++ {
			if opts.MaxLines > 0 && usedLines >= opts.MaxLines {
				layout.overflow = true
				break
			}
			if r > 0 {
				curY += opts.LineSpacing + gap*0.5
			}
			remRowLines := 0
			if opts.MaxLines > 0 {
				remRowLines = opts.MaxLines - usedLines
			}
			rowLayouts := make([]RichLayout, cols)
			rowH := baseLineH
			rowLines := 1
			for c := 0; c < cols; c++ {
				ci := r*cols + c
				if ci >= len(blk.cells) {
					continue
				}
				cellOpts := opts
				cellOpts.MaxWidth = colW[c]
				cellOpts.MaxLines = remRowLines
				if colW[c] > 0 && cellOpts.Wrap == WrapDefault {
					cellOpts.Wrap = WrapWordSmart
				}
				sub := layoutRichItemsBitmap(font, blk.cells[ci], cellOpts, baseScale, indentStep, dir)
				if sub.overflow {
					layout.overflow = true
				}
				rowLayouts[c] = sub
				if float32(sub.Size.Height) > rowH {
					rowH = float32(sub.Size.Height)
				}
				if len(sub.Lines) > rowLines {
					rowLines = len(sub.Lines)
				}
			}
			for c := 0; c < cols; c++ {
				ci := r*cols + c
				if ci >= len(blk.cells) {
					continue
				}
				if bg := tbl.cells[ci].bgColor; bg != 0 && bg != core.Transparent {
					appendRichBgRect(&layout.bgRects, colX[c], curY, colW[c], rowH, bg, -1)
				}
				offsetRichLayoutInto(&layout, rowLayouts[c], colX[c], curY)
			}
			usedLines += rowLines
			curY += rowH
		}
	}

	layout.Size = core.Size{
		Width:  core.Points(maxW),
		Height: core.Points(curY),
	}
	return layout
}

func layoutRichItemsBitmap(font *Font, items []indexedRichToken, opts RichOptions, baseScale, indentStep float32, dir RichDirection) RichLayout {
	if len(items) == 0 {
		return RichLayout{}
	}
	tc := tabConfig{tabWidth: opts.TabWidth, tabStops: opts.TabStops}
	if opts.WritingMode == WritingVerticalRL {
		return layoutRichItemsBitmapVertical(font, items, opts, baseScale, tc)
	}
	spaceAdv := font.tabSpaceAdvance(baseScale)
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
				if tok.Rune == '\t' {
					penX = nextTabStop(penX, tc, spaceAdv)
					hasPrev = false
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

	// Lines wrap at the widths they draw at, with their Arabic letters joined, and each wrapped line joins its letters on its own, so a letter at a line's end draws unjoined.
	measureJoined := func(seq []indexedRichToken) float32 {
		return measureSeq(shapeRichArabicLine(font, opts, seq))
	}
	lo := font.lineLayoutOptions(opts.Options)
	lo.MaxLines = effectiveCapLines(opts.MaxLines, sanitizeNonNegFinite32(opts.MaxHeight), font.LineHeight*baseScale, opts.LineSpacing, opts.Overrun)
	wrapped, overflow := layoutRichLines(items, lo, indentStep, measureJoined)
	if len(wrapped) == 0 {
		return RichLayout{overflow: overflow}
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
		Lines:    make([]RichLine, 0, len(orderedLines)),
		overflow: overflow,
	}

	var curY float32
	var maxLineW float32

	for lineIdx, line := range orderedLines {
		wl := wrapped[lineIdx]
		lineW := measureSeq(line)
		indentPx := effectiveIndentPx(wl.indent, indentStep, opts.MaxWidth)
		lineAlign := opts.Align
		if wl.hasAlign {
			lineAlign = wl.align
		}
		effMaxW := opts.MaxWidth
		if effMaxW > 0 {
			effMaxW = max(0, opts.MaxWidth-indentPx)
		}
		clusters := groupRichClusters(line)
		resolvedAlign := resolveAlign(lineAlign, lineDirs[lineIdx])
		var plan justifyPlan
		if resolvedAlign == AlignJustify {
			if effMaxW > 0 && wl.softBreak && lineW < effMaxW {
				plan = buildRichClusterJustifyPlan(clusters, lineW, effMaxW)
			}
			if plan.active {
				resolvedAlign = AlignLeft
			} else {
				resolvedAlign = resolveAlign(AlignStart, lineDirs[lineIdx])
			}
		}
		spanW := lineW
		if plan.active {
			spanW = effMaxW
		}
		effLineW := spanW
		if indentPx > 0 {
			effLineW = indentPx + spanW
		}
		if effLineW > maxLineW {
			maxLineW = effLineW
		}
		var startX float32
		if lineDirs[lineIdx] == l10n.DirRTL && opts.MaxWidth > 0 {
			startX = alignedX(0, spanW, effMaxW, resolvedAlign)
		} else {
			startX = indentPx + alignedX(0, spanW, effMaxW, resolvedAlign)
		}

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
			Width:    spanW,
			Height:   lineH,
			Baseline: ascent,
		})

		var penX float32
		var prevRune rune
		var prevFont *Font
		var prevScale float32
		hasPrev := false

		for clIdx, cl := range clusters {
			clusterStartX := startX + penX
			clusterRuneStart := -1
			clusterRuneEnd := -1
			clusterLink := -1
			clusterIsEllipsis := cl[0].isEllipsis
			clusterRTL := cl[0].rtl

			for _, it := range cl {
				tok := it.token
				itemScale := baseScale * tok.Style.effectiveScale()
				if it.linkIndex >= 0 && clusterLink < 0 {
					clusterLink = it.linkIndex
				}
				if tok.Kind == TokenGlyph && !it.isEllipsis && it.runeStart >= 0 {
					if clusterRuneStart < 0 || it.runeStart < clusterRuneStart {
						clusterRuneStart = it.runeStart
					}
					if it.runeStart+1 > clusterRuneEnd {
						clusterRuneEnd = it.runeStart + 1
					}
				}
				switch tok.Kind {
				case TokenGlyph:
					if it.ligated {
						continue
					}
					if tok.Rune == '\t' {
						tokStartX := startX + penX
						nextX := nextTabStop(penX, tc, spaceAdv)
						adv := nextX - penX
						appendRichBgRect(&layout.bgRects, tokStartX, curY, adv, lineH, tok.Style.BgColor, it.index)
						penX = nextX
						hasPrev = false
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
					tokStartX := startX + penX
					adv := g.XAdvance * itemScale
					if g.Frame.W > 0 && g.Frame.H > 0 {
						gTop := baselineY - fontBase(af)*itemScale + g.YOffset*itemScale
						rStart, rEnd := it.runeStart, it.runeStart+1
						if it.isEllipsis || it.runeStart < 0 {
							rStart, rEnd = -1, -1
						}
						layout.Placements = append(layout.Placements, RichPlacement{
							Index:      it.index,
							Kind:       TokenGlyph,
							Rune:       tok.Rune,
							Text:       string(tok.Rune),
							Glyph:      g,
							Font:       af,
							Style:      tok.Style,
							Scale:      itemScale,
							X:          tokStartX + g.XOffset*itemScale,
							Y:          gTop,
							W:          g.Frame.W * itemScale,
							H:          g.Frame.H * itemScale,
							BaselineY:  baselineY,
							Line:       lineIdx,
							RuneStart:  rStart,
							RuneEnd:    rEnd,
							FauxBold:   fauxB,
							FauxItalic: fauxI,
						})
					}
					appendRichBgRect(&layout.bgRects, tokStartX, curY, adv, lineH, tok.Style.BgColor, it.index)
					penX += adv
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
					tokStartX := startX + penX
					if iw > 0 && ih > 0 {
						iconY := baselineY - ih + bOff
						layout.Placements = append(layout.Placements, RichPlacement{
							Index:     it.index,
							Kind:      TokenIcon,
							Icon:      icon,
							Style:     tok.Style,
							Scale:     itemScale,
							X:         tokStartX,
							Y:         iconY,
							W:         iw,
							H:         ih,
							BaselineY: baselineY,
							Line:      lineIdx,
							RuneStart: -1,
							RuneEnd:   -1,
						})
					}
					appendRichBgRect(&layout.bgRects, tokStartX, curY, adv, lineH, tok.Style.BgColor, it.index)
					penX += adv
				}
			}

			if plan.active && clIdx < len(plan.gapMask) && plan.gapMask[clIdx] {
				gapStartX := startX + penX
				penX += plan.perGap
				hasPrev = false
				if len(cl) > 0 && cl[0].token.Style.BgColor != 0 {
					appendRichBgRect(&layout.bgRects, gapStartX, curY, plan.perGap, lineH, cl[0].token.Style.BgColor, cl[0].index)
				}
			}

			clusterW := (startX + penX) - clusterStartX
			if clusterW > 0 {
				if clusterLink >= 0 {
					appendRichLinkRect(&layout.linkRects, clusterLink, lineIdx, false, clusterStartX, curY, clusterW, lineH)
				}
				if !clusterIsEllipsis && clusterRuneStart >= 0 {
					layout.glyphCells = append(layout.glyphCells, richGlyphCell{
						runeStart: clusterRuneStart,
						runeEnd:   clusterRuneEnd,
						line:      lineIdx,
						bounds: core.Bounds{
							Origin: core.Point{X: core.Points(clusterStartX), Y: core.Points(curY)},
							Size:   core.Size{Width: core.Points(clusterW), Height: core.Points(lineH)},
						},
						rtl: clusterRTL,
					})
				}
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
	if d == nil || len(rt.Tokens) == 0 || !finite32(opts.Scale) || opts.Scale < 0 || !finite32(style.Alpha) || style.Alpha < 0 || !finite32(opts.Alpha) || opts.Alpha < 0 {
		return RichLayout{}
	}
	baseScale := resolveScale(opts.Scale)
	maxW := sanitizeNonNegFinite32(style.MaxWidth)
	if maxW <= 0 {
		maxW = sanitizeNonNegFinite32(opts.MaxWidth)
	}
	maxH := sanitizeNonNegFinite32(style.MaxHeight)
	if maxH <= 0 {
		maxH = sanitizeNonNegFinite32(opts.MaxHeight)
	}
	fitToBox := style.FitToBox || opts.FitToBox
	minScale := style.MinScale
	if !finite32(minScale) || minScale <= 0 {
		minScale = opts.MinScale
	}
	if fitToBox && (maxW > 0 || maxH > 0) {
		baseSpacing := style.LineSpacing
		if baseSpacing == 0 {
			baseSpacing = opts.LineSpacing
		}
		if !finite32(baseSpacing) {
			baseSpacing = 0
		}
		baseTC := tabConfig{tabWidth: style.TabWidth, tabStops: style.TabStops}
		if baseTC.tabWidth <= 0 && len(baseTC.tabStops) == 0 {
			baseTC = tabConfig{tabWidth: opts.TabWidth, tabStops: opts.TabStops}
		}
		minFactor := resolveFitMinScale(1, minScale)
		if style.MinScale <= 0 && opts.MinScale > 0 && finite32(opts.MinScale) {
			minFactor = resolveFitMinScale(baseScale, opts.MinScale) / baseScale
		}
		bestFactor := fitBoxScale(1, minFactor, func(factor float32) bool {
			probeStyle := style
			probeStyle.FitToBox = false
			probeStyle.Overrun = OverrunNone
			probeStyle.LineSpacing = baseSpacing * factor
			scaledTC := baseTC.scaled(factor)
			probeStyle.TabWidth = scaledTC.tabWidth
			probeStyle.TabStops = scaledTC.tabStops
			probeOpts := opts
			probeOpts.Scale = baseScale * factor
			probeOpts.FitToBox = false
			probeOpts.Overrun = OverrunNone
			probeOpts.LineSpacing = baseSpacing * factor
			probeOpts.TabWidth = scaledTC.tabWidth
			probeOpts.TabStops = scaledTC.tabStops
			sub := layoutRichPlatformResolved(d, rt, probeStyle, probeOpts)
			if sub.overflow {
				return false
			}
			if maxW > 0 && float32(sub.Size.Width) > maxW+1e-3 {
				return false
			}
			if maxH > 0 && float32(sub.Size.Height) > maxH+1e-3 {
				return false
			}
			return true
		})
		finalStyle := style
		finalStyle.FitToBox = false
		finalStyle.LineSpacing = baseSpacing * bestFactor
		scaledTC := baseTC.scaled(bestFactor)
		finalStyle.TabWidth = scaledTC.tabWidth
		finalStyle.TabStops = scaledTC.tabStops
		finalOpts := opts
		finalOpts.Scale = baseScale * bestFactor
		finalOpts.FitToBox = false
		finalOpts.LineSpacing = baseSpacing * bestFactor
		finalOpts.TabWidth = scaledTC.tabWidth
		finalOpts.TabStops = scaledTC.tabStops
		return layoutRichPlatformResolved(d, rt, finalStyle, finalOpts)
	}
	return layoutRichPlatformResolved(d, rt, style, opts)
}

func layoutRichPlatformResolved(d *core.Drawing, rt RichText, style PlatformStyle, opts RichOptions) RichLayout {
	items, totalUnits, plainRuneCount := indexRichTokens(rt)
	var links []RichLink
	if len(rt.Links) > 0 {
		links = append([]RichLink(nil), rt.Links...)
	}
	if len(items) == 0 {
		return RichLayout{TotalUnits: totalUnits, Links: links, isPlatform: true, plainRuneCount: plainRuneCount}
	}

	baseScale := resolveScale(opts.Scale)
	maxWidth := sanitizeNonNegFinite32(style.MaxWidth)
	if maxWidth <= 0 {
		maxWidth = sanitizeNonNegFinite32(opts.MaxWidth)
	}
	maxHeight := sanitizeNonNegFinite32(style.MaxHeight)
	if maxHeight <= 0 {
		maxHeight = sanitizeNonNegFinite32(opts.MaxHeight)
	}
	align := style.Align
	if align == AlignLeft && opts.Align != AlignLeft {
		align = opts.Align
	}
	lineSpacing := style.LineSpacing
	if lineSpacing == 0 {
		lineSpacing = opts.LineSpacing
	}
	writingMode := style.WritingMode
	if writingMode == WritingHorizontal && opts.WritingMode != WritingHorizontal {
		writingMode = opts.WritingMode
	}
	tc := tabConfig{tabWidth: style.TabWidth, tabStops: style.TabStops}
	if tc.tabWidth <= 0 && len(tc.tabStops) == 0 {
		tc = tabConfig{tabWidth: opts.TabWidth, tabStops: opts.TabStops}
	}
	grad := style.Gradient
	if !grad.Active() && opts.Gradient.Active() {
		grad = opts.Gradient
	}

	baseFont := resolvePlatformFont(style.Font)
	baseLineH, baseAsc, baseDesc := platformFontMetrics(d, resolveRichPlatformFont(baseFont, RichStyle{Scale: 1}, baseScale), style.LineHeight*baseScale)
	indentStep := float32(baseFont.Size) * 1.5 * baseScale
	if indentStep <= 0 {
		indentStep = 24 * baseScale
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
	defEffects := mergeTextEffects(style.Effects, opts.Effects)

	blocks := splitRichBlocks(items, rt.tables)
	if len(blocks) == 1 && blocks[0].table == nil {
		var layout RichLayout
		if writingMode == WritingVerticalRL {
			layout = layoutRichItemsPlatformVertical(d, blocks[0].items, style, opts, baseFont, baseScale, maxWidth, maxHeight, lineSpacing, align, baseLineH, wrapMode, lineBreak, overrun, maxLines, tc)
		} else {
			layout = layoutRichItemsPlatform(d, blocks[0].items, style, opts, baseFont, baseScale, maxWidth, maxHeight, lineSpacing, indentStep, firstLineOffsetY, align, dir, baseLineH, baseAsc, baseDesc, wrapMode, lineBreak, overrun, maxLines, tc, iconAdvance)
		}
		layout.TotalUnits = totalUnits
		layout.Links = links
		layout.isPlatform = true
		layout.platformColor = defColor
		layout.platformAlpha = effAlpha
		layout.platformEffects = defEffects
		layout.platformGradient = grad
		layout.plainRuneCount = plainRuneCount
		return layout
	}

	layout := RichLayout{
		TotalUnits:       totalUnits,
		Links:            links,
		isPlatform:       true,
		platformColor:    defColor,
		platformAlpha:    effAlpha,
		platformEffects:  defEffects,
		platformGradient: grad,
		plainRuneCount:   plainRuneCount,
	}

	curY := firstLineOffsetY
	var maxLineW float32
	var totalH float32
	usedLines := 0

	for bi, blk := range blocks {
		if maxLines > 0 && usedLines >= maxLines {
			layout.overflow = true
			break
		}
		if bi > 0 {
			curY += lineSpacing
			totalH += lineSpacing
		}
		if blk.table == nil {
			remLines := 0
			if maxLines > 0 {
				remLines = maxLines - usedLines
			}
			sub := layoutRichItemsPlatform(d, blk.items, style, opts, baseFont, baseScale, maxWidth, 0, lineSpacing, indentStep, 0, align, dir, baseLineH, baseAsc, baseDesc, wrapMode, lineBreak, overrun, remLines, tc, iconAdvance)
			if sub.overflow {
				layout.overflow = true
			}
			offsetRichLayoutInto(&layout, sub, 0, curY)
			usedLines += len(sub.Lines)
			if float32(sub.Size.Width) > maxLineW {
				maxLineW = float32(sub.Size.Width)
			}
			curY += float32(sub.Size.Height)
			totalH += float32(sub.Size.Height)
			continue
		}

		tbl := blk.table
		cols := tbl.cols
		gap := defaultTableGap * baseScale
		if tbl.hasGap {
			gap = tbl.gap * baseScale
		}
		indentPx := effectiveIndentPx(tbl.indent, indentStep, maxWidth)
		availW := maxWidth
		if availW > 0 {
			availW = max(1, maxWidth-indentPx)
		}

		colNat := make([]float32, cols)
		for ci, cellItems := range blk.cells {
			if len(cellItems) == 0 {
				continue
			}
			sub := layoutRichItemsPlatform(d, cellItems, style, opts, baseFont, baseScale, 0, 0, lineSpacing, indentStep, 0, align, dir, baseLineH, baseAsc, baseDesc, WrapNone, lineBreak, OverrunNone, 0, tc, iconAdvance)
			c := ci % cols
			if float32(sub.Size.Width) > colNat[c] {
				colNat[c] = float32(sub.Size.Width)
			}
		}

		colW := computeTableColumnWidths(colNat, availW, gap)
		var tableW float32
		for c := 0; c < cols; c++ {
			tableW += colW[c]
		}
		if cols > 1 {
			tableW += gap * float32(cols-1)
		}
		tableAlign := align
		if tbl.hasAlign {
			tableAlign = tbl.align
		}
		if tableAlign == AlignJustify {
			tableAlign = AlignStart
		}
		tableDir := resolveBaseDirection(dir, tableAutoDirection(blk.cells))
		tableOriginX := indentPx + alignedX(0, tableW, availW, resolveAlign(tableAlign, tableDir))
		if tableDir == l10n.DirRTL && maxWidth > 0 {
			tableOriginX = alignedX(0, tableW, availW, resolveAlign(tableAlign, tableDir))
		}
		colX := make([]float32, cols)
		if tableDir == l10n.DirRTL {
			x := tableOriginX + tableW
			for c := 0; c < cols; c++ {
				x -= colW[c]
				colX[c] = x
				x -= gap
			}
		} else {
			x := tableOriginX
			for c := 0; c < cols; c++ {
				colX[c] = x
				x += colW[c] + gap
			}
		}
		if indentPx+tableW > maxLineW {
			maxLineW = indentPx + tableW
		}

		rows := (len(blk.cells) + cols - 1) / cols
		for r := 0; r < rows; r++ {
			if maxLines > 0 && usedLines >= maxLines {
				layout.overflow = true
				break
			}
			if r > 0 {
				curY += lineSpacing + gap*0.5
				totalH += lineSpacing + gap*0.5
			}
			remRowLines := 0
			if maxLines > 0 {
				remRowLines = maxLines - usedLines
			}
			rowLayouts := make([]RichLayout, cols)
			rowH := baseLineH
			rowLines := 1
			for c := 0; c < cols; c++ {
				ci := r*cols + c
				if ci >= len(blk.cells) {
					continue
				}
				cellWrap := wrapMode
				if colW[c] > 0 && cellWrap == WrapDefault {
					cellWrap = WrapWordSmart
				}
				sub := layoutRichItemsPlatform(d, blk.cells[ci], style, opts, baseFont, baseScale, colW[c], 0, lineSpacing, indentStep, 0, align, dir, baseLineH, baseAsc, baseDesc, cellWrap, lineBreak, overrun, remRowLines, tc, iconAdvance)
				if sub.overflow {
					layout.overflow = true
				}
				rowLayouts[c] = sub
				if float32(sub.Size.Height) > rowH {
					rowH = float32(sub.Size.Height)
				}
				if len(sub.Lines) > rowLines {
					rowLines = len(sub.Lines)
				}
			}
			for c := 0; c < cols; c++ {
				ci := r*cols + c
				if ci >= len(blk.cells) {
					continue
				}
				if bg := tbl.cells[ci].bgColor; bg != 0 && bg != core.Transparent {
					appendRichBgRect(&layout.bgRects, colX[c], curY, colW[c], rowH, bg, -1)
				}
				offsetRichLayoutInto(&layout, rowLayouts[c], colX[c], curY)
			}
			usedLines += rowLines
			curY += rowH
			totalH += rowH
		}
	}

	layout.Size = core.Size{
		Width:  core.Points(maxLineW),
		Height: core.Points(totalH),
	}
	return layout
}

func layoutRichItemsPlatform(
	d *core.Drawing,
	items []indexedRichToken,
	style PlatformStyle,
	opts RichOptions,
	baseFont core.Font,
	baseScale, maxWidth, maxHeight, lineSpacing, indentStep, firstLineOffsetY float32,
	align Align,
	dir RichDirection,
	baseLineH, baseAsc, baseDesc float32,
	wrapMode Wrap,
	lineBreak LineBreakStyle,
	overrun Overrun,
	maxLines int,
	tc tabConfig,
	iconAdvance func(RichToken) (float32, bool),
) RichLayout {
	if len(items) == 0 {
		return RichLayout{isPlatform: true}
	}
	baseScaledFont := resolveRichPlatformFont(baseFont, RichStyle{Scale: 1}, baseScale)
	spaceAdv := platformSpaceAdvance(d, baseScaledFont)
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
				if tok.Rune == '\t' {
					flushRun()
					width = nextTabStop(width, tc, spaceAdv)
					continue
				}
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

	effMaxLines := effectiveCapLines(maxLines, maxHeight, baseLineH, lineSpacing, overrun)
	wrapped, overflow := layoutRichLines(items, LineLayoutOptions{
		MaxWidth:  maxWidth,
		Wrap:      wrapMode,
		LineBreak: lineBreak,
		Overrun:   overrun,
		MaxLines:  effMaxLines,
		Ellipsis:  "…",
	}, indentStep, measureSeq)
	if len(wrapped) == 0 {
		return RichLayout{isPlatform: true, overflow: overflow}
	}

	layout := RichLayout{
		Lines:      make([]RichLine, 0, len(wrapped)),
		isPlatform: true,
		overflow:   overflow,
	}

	curY := firstLineOffsetY
	var maxLineW float32
	var totalH float32

	for lineIdx, wl := range wrapped {
		line := wl.tokens
		baseDir := resolveBaseDirection(dir, wl.autoDir)
		shapedItems := shapePlatformLine(d, line, baseDir, baseFont, baseScale, iconAdvance)
		// Resolve tab item widths sequentially along the line.
		var lineW float32
		for i := range shapedItems {
			if shapedItems[i].tab != nil {
				nextX := nextTabStop(lineW, tc, spaceAdv)
				shapedItems[i].width = nextX - lineW
				lineW = nextX
			} else {
				lineW += shapedItems[i].width
			}
		}
		indentPx := effectiveIndentPx(wl.indent, indentStep, maxWidth)
		lineAlign := align
		if wl.hasAlign {
			lineAlign = wl.align
		}
		effMaxW := maxWidth
		if effMaxW > 0 {
			effMaxW = max(0, maxWidth-indentPx)
		}
		resolvedAlign := resolveAlign(lineAlign, baseDir)
		var extraAfter []float32
		justified := false
		if resolvedAlign == AlignJustify {
			if effMaxW > 0 && wl.softBreak && lineW < effMaxW {
				var ok bool
				shapedItems, extraAfter, ok = justifyPlatformItems(d, shapedItems, lineW, effMaxW)
				justified = ok
			}
			if justified {
				resolvedAlign = AlignLeft
			} else {
				resolvedAlign = resolveAlign(AlignStart, baseDir)
			}
		}
		spanW := lineW
		if justified {
			spanW = effMaxW
		}
		effLineW := spanW
		if indentPx > 0 {
			effLineW = indentPx + spanW
		}
		if effLineW > maxLineW {
			maxLineW = effLineW
		}
		var startX float32
		if baseDir == l10n.DirRTL && maxWidth > 0 {
			startX = alignedX(0, spanW, effMaxW, resolvedAlign)
		} else {
			startX = indentPx + alignedX(0, spanW, effMaxW, resolvedAlign)
		}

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
			Width:    spanW,
			Height:   lineH,
			Baseline: ascent,
		})

		penX := startX
		for itemIdx, item := range shapedItems {
			exGap := float32(0)
			if itemIdx < len(extraAfter) {
				exGap = extraAfter[itemIdx]
			}
			if item.tab != nil {
				tabTok := item.tab
				tabW := item.width
				appendRichBgRect(&layout.bgRects, penX, curY, tabW, lineH, tabTok.token.Style.BgColor, tabTok.index)
				if tabTok.linkIndex >= 0 {
					appendRichLinkRect(&layout.linkRects, tabTok.linkIndex, lineIdx, false, penX, curY, tabW, lineH)
				}
				if !tabTok.isEllipsis && tabTok.runeStart >= 0 && tabW > 0 {
					layout.glyphCells = append(layout.glyphCells, richGlyphCell{
						runeStart: tabTok.runeStart,
						runeEnd:   tabTok.runeStart + 1,
						line:      lineIdx,
						bounds: core.Bounds{
							Origin: core.Point{X: core.Points(penX), Y: core.Points(curY)},
							Size:   core.Size{Width: core.Points(tabW), Height: core.Points(lineH)},
						},
						rtl: tabTok.rtl,
					})
				}
				penX += tabW + exGap
				continue
			}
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
					cx := penX + run.clusterX(*cl)
					cw := cl.end - cl.start
					cellW := cw
					if k == len(run.clusters)-1 && exGap > 0 {
						cellW += exGap
					}
					appendRichBgRect(&layout.bgRects, cx, curY, cellW, lineH, cl.style.BgColor, cl.index)
					if cl.linkIndex >= 0 {
						appendRichLinkRect(&layout.linkRects, cl.linkIndex, lineIdx, false, cx, curY, cellW, lineH)
					}
					if !cl.isEllipsis && cl.runeStart >= 0 && cellW > 0 {
						layout.glyphCells = append(layout.glyphCells, richGlyphCell{
							runeStart: cl.runeStart,
							runeEnd:   cl.runeEnd,
							line:      lineIdx,
							bounds: core.Bounds{
								Origin: core.Point{X: core.Points(cx), Y: core.Points(curY)},
								Size:   core.Size{Width: core.Points(cellW), Height: core.Points(lineH)},
							},
							rtl: run.rtl,
						})
					}
					if cl.text == " " || cl.text == "\t" {
						continue
					}
					r, _ := utf8.DecodeRuneInString(cl.text)
					rStart, rEnd := cl.runeStart, cl.runeEnd
					if cl.isEllipsis || cl.runeStart < 0 {
						rStart, rEnd = -1, -1
					}
					cl.placement = len(layout.Placements)
					layout.Placements = append(layout.Placements, RichPlacement{
						Index:        cl.index,
						Kind:         TokenGlyph,
						Rune:         r,
						Text:         cl.text,
						Style:        cl.style,
						Scale:        baseScale * cl.style.effectiveScale(),
						X:            cx,
						Y:            baselineY - gAsc,
						W:            cw,
						H:            gAsc + gDesc,
						BaselineY:    baselineY,
						Line:         lineIdx,
						RuneStart:    rStart,
						RuneEnd:      rEnd,
						PlatformFont: run.font,
						isPlatform:   true,
					})
				}
				layout.platformRuns = append(layout.platformRuns, run)
				penX += item.width + exGap
				continue
			}
			tok := item.icon.token
			itemScale := baseScale * tok.Style.effectiveScale()
			icon, _ := opts.Icons(tok.IconName)
			iw, ih, _, bOff := resolveIconMetrics(icon, tok, itemScale)
			appendRichBgRect(&layout.bgRects, penX, curY, item.width+exGap, lineH, tok.Style.BgColor, item.icon.index)
			if item.icon.linkIndex >= 0 {
				appendRichLinkRect(&layout.linkRects, item.icon.linkIndex, lineIdx, false, penX, curY, item.width+exGap, lineH)
			}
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
					RuneStart:  -1,
					RuneEnd:    -1,
					isPlatform: true,
				})
			}
			penX += item.width + exGap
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
// opts.SDFFont is set, signed-distance-field rich rendering is used; otherwise
// when opts.Platform is set, platform-text rich span rendering is used.
func DrawRich(d *core.Drawing, font *Font, rt RichText, pos core.Point, opts RichOptions) {
	if d == nil || len(rt.Tokens) == 0 || !finite32(opts.Scale) || opts.Scale < 0 || !finite32(opts.Alpha) || opts.Alpha < 0 {
		return
	}
	if font == nil {
		if opts.SDFFont != nil {
			DrawRichSDF(d, opts.SDFFont, rt, pos, opts)
			return
		}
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
	if d == nil || (len(layout.Placements) == 0 && len(layout.bgRects) == 0) || !finite32(opts.Alpha) || opts.Alpha < 0 || !finite32(opts.Scale) || opts.Scale < 0 {
		return
	}
	if layout.sdfFont != nil {
		drawSDFRichLayout(d, layout, pos, opts, visibleLimit)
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

	drawRichBgRects(d, layout.bgRects, ox, oy, baseAlpha, visibleLimit)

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
			frame := sprite.Frame{X: 0, Y: 0, W: entry.w, H: entry.h}
			drawBitmapPlacementImage(d, entry.img, frame, ox+p.X+dx-padPts, oy+p.Y+dy-padPts, entry.w*p.Scale, entry.h*p.Scale, p.Rotated)
			return
		}
		frame := p.Glyph.Frame
		if stampFallback && outlinePts > 0 {
			for _, dir := range bitmapOutlineFallbackDirs {
				if !p.Rotated {
					d.DrawTintedImageFrom(
						atlas.Image, col,
						frame.X, frame.Y, frame.W, frame.H,
						ox+p.X+dx+dir[0]*outlinePts, oy+p.Y+dy+dir[1]*outlinePts,
						p.W, p.H,
					)
				} else {
					cx := ox + p.X + dx + dir[0]*outlinePts + p.W*0.5
					cy := oy + p.Y + dy + dir[1]*outlinePts + p.H*0.5
					d.Save().Translate(cx, cy).Rotate(math.Pi/2).
						DrawTintedImageFrom(atlas.Image, col, frame.X, frame.Y, frame.W, frame.H, -p.W*0.5, -p.H*0.5, p.W, p.H).
						Restore()
				}
			}
		} else {
			if !p.Rotated {
				d.DrawTintedImageFrom(
					atlas.Image, col,
					frame.X, frame.Y, frame.W, frame.H,
					ox+p.X+dx, oy+p.Y+dy,
					p.W, p.H,
				)
			} else {
				cx := ox + p.X + dx + p.W*0.5
				cy := oy + p.Y + dy + p.H*0.5
				d.Save().Translate(cx, cy).Rotate(math.Pi/2).
					DrawTintedImageFrom(atlas.Image, col, frame.X, frame.Y, frame.W, frame.H, -p.W*0.5, -p.H*0.5, p.W, p.H).
					Restore()
			}
		}
	}

	useGrad := opts.Gradient.Active()
	var ng normalizedGradient
	var globalGradBox gradientBox
	var lineGradBoxes map[int]gradientBox
	if useGrad {
		ng = normalizeGradient(opts.Gradient)
		globalGradBox, lineGradBoxes = richPlacementsGradientBoxes(layout.Placements, ox, oy, opts.Gradient.PerLine)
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
			applyGrad := false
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
				if useGrad && p.Style.Color == 0 && colOverride == nil {
					applyGrad = true
				} else {
					col = resolvePlacementColor(p, opts.Color, colOverride)
					if col == 0 {
						col = core.RGB(0xffffff)
					}
				}
			}
			if !applyGrad && col&0xff == 0 {
				continue
			}
			d.Save()
			if baseAlpha < 1 {
				d.SetAlpha(baseAlpha)
			}
			if applyGrad {
				box := globalGradBox
				if opts.Gradient.PerLine {
					if lb, ok := lineGradBoxes[p.Line]; ok && lb.valid() {
						box = lb
					}
				}
				if box.valid() {
					d.SetFillGradient(box.toCanvasLinear(ng))
				} else {
					d.SetFillColor(core.RGB(0xffffff))
				}
			} else {
				d.SetFillColor(col)
			}
			if layout.vertical {
				dm := bitmapDecorationMetrics(oy+p.Y+dy, p.Font.LineHeight, p.Font.Base, p.Scale)
				colX, colW := ox+p.X+dx, p.W
				if p.Line >= 0 && p.Line < len(layout.Lines) {
					colX = ox + layout.Lines[p.Line].X + dx
					colW = layout.Lines[p.Line].Width
				}
				slotH := max(p.H, p.Font.LineHeight*p.Scale)
				slotY := oy + p.BaselineY - slotH*0.5 + dy
				if fx.Underline {
					d.FillRect(colX+colW+offX-pad, slotY+offY-pad, dm.thickness+2*pad, slotH+2*pad)
				}
				if fx.Strike {
					d.FillRect(colX+colW*0.5-dm.thickness*0.5+offX-pad, slotY+offY-pad, dm.thickness+2*pad, slotH+2*pad)
				}
				d.Restore()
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

		if p.Kind == TokenGlyph && useGrad && p.Style.Color == 0 && colOverride == nil && p.Font != nil {
			atlas := p.Font.Pages[p.Glyph.Page]
			if atlas != nil {
				flushBatch()
				box := globalGradBox
				if opts.Gradient.PerLine {
					if lb, ok := lineGradBoxes[p.Line]; ok && lb.valid() {
						box = lb
					}
				}
				if baseAlpha < 1 {
					d.Save()
					d.SetAlpha(baseAlpha)
				}
				if img, iw, ih, ok := p.Font.cachedGradientGlyph(atlas, p.Glyph, px, py, p.Scale, p.Rotated, ng, box); ok {
					frame := sprite.Frame{X: 0, Y: 0, W: iw, H: ih}
					drawBitmapPlacementImage(d, img, frame, px, py, iw*p.Scale, ih*p.Scale, p.Rotated)
					if p.FauxBold {
						drawBitmapPlacementImage(d, img, frame, px+p.Scale, py, iw*p.Scale, ih*p.Scale, p.Rotated)
					}
				} else {
					cx := float64(px) + float64(p.W)*0.5
					cy := float64(py) + float64(p.H)*0.5
					col := ng.sampleColor(box.projectT(ng, cx, cy))
					frame := p.Glyph.Frame
					if !p.Rotated {
						d.DrawTintedImageFrom(atlas.Image, col, frame.X, frame.Y, frame.W, frame.H, px, py, p.W, p.H)
					} else {
						d.Save().Translate(float32(cx), float32(cy)).Rotate(math.Pi/2).
							DrawTintedImageFrom(atlas.Image, col, frame.X, frame.Y, frame.W, frame.H, -p.W*0.5, -p.H*0.5, p.W, p.H).
							Restore()
					}
				}
				if baseAlpha < 1 {
					d.Restore()
				}
				continue
			}
		}

		atlas, sp, ok := buildPlacementSprite(p, ox+dx, oy+dy, baseAlpha, effColor, opts.Z)
		if !ok || atlas == nil {
			continue
		}

		if p.Kind == TokenGlyph && p.Rotated {
			flushBatch()
			if sp.Alpha < 1 {
				d.Save()
				d.SetAlpha(sp.Alpha)
			}
			drawBitmapPlacementImage(d, atlas.Image, sp.Frame, sp.X, sp.Y, sp.Frame.W*sp.ScaleX, sp.Frame.H*sp.ScaleY, true)
			if p.FauxBold {
				drawBitmapPlacementImage(d, atlas.Image, sp.Frame, sp.X+p.Scale, sp.Y, sp.Frame.W*sp.ScaleX, sp.Frame.H*sp.ScaleY, true)
			}
			if sp.Alpha < 1 {
				d.Restore()
			}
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
	drawRichBgRects(d, layout.bgRects, ox, oy, 1, visibleLimit)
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
	grad := opts.Gradient
	if !grad.Active() {
		grad = layout.platformGradient
	}
	useGrad := grad.Active()
	var ng normalizedGradient
	var globalGradBox gradientBox
	var lineGradBoxes map[int]gradientBox
	if useGrad {
		ng = normalizeGradient(grad)
		globalGradBox, lineGradBoxes = richPlacementsGradientBoxes(layout.Placements, ox, oy, grad.PerLine)
	}

	drawPlatformSpan := func(txt string, sx, baseY, spanW float32, pf core.Font, col core.Color, fx TextEffects, rotated bool, applyGrad bool, lineIdx int) {
		var spanGrad *core.CanvasGradient
		var spanGradBox gradientBox
		if applyGrad {
			box := globalGradBox
			if grad.PerLine {
				if lb, ok := lineGradBoxes[lineIdx]; ok && lb.valid() {
					box = lb
				}
			}
			if box.valid() {
				spanGradBox = box
				spanGrad = box.toCanvasLinear(ng)
			}
		}
		if fx.IsZero() && !rotated && spanGrad == nil {
			applyColor(col)
			d.FillText(txt, sx, baseY, pf)
			return
		}
		d.Save()
		if spanGrad != nil {
			d.SetFillGradient(spanGrad)
		} else if col != 0 {
			d.SetFillColor(col)
		}
		hasShadow := fx.hasShadow()
		hasOutline := fx.hasOutline()
		hasLines := fx.Underline || fx.Strike
		var dm lineDecorationMetrics
		var vertSlotH float32
		if hasLines {
			m := d.TextMetrics("Mg", pf)
			dm = platformDecorationMetrics(baseY, m.Ascent, m.Descent, float32(pf.Size))
			if layout.vertical {
				vertSlotH = m.LineHeight
				if vertSlotH <= 0 {
					vertSlotH = m.Ascent + m.Descent
				}
				if vertSlotH <= 0 {
					vertSlotH = float32(pf.Size) * 1.2
				}
			}
		}
		if hasShadow {
			blur := fx.ShadowBlur
			if !finite32(blur) || blur < 0 {
				blur = 0
			}
			d.SetShadow(fx.ShadowColor, float32(fx.Shadow.X), float32(fx.Shadow.Y), blur)
		}
		drawOp := func(stroke bool) {
			if rotated {
				d.Save().Translate(sx, baseY).Rotate(math.Pi / 2).
					SetTextAlign(core.TextAlignCenter).
					SetTextBaseline(core.BaselineMiddle)
				if !stroke && spanGrad != nil && spanGradBox.valid() {
					d.SetFillGradient(spanGradBox.toCanvasLinearRotated(ng, sx, baseY))
				}
				if stroke {
					d.StrokeText(txt, 0, 0, pf)
				} else {
					d.FillText(txt, 0, 0, pf)
				}
				d.Restore()
				return
			}
			if stroke {
				d.StrokeText(txt, sx, baseY, pf)
			} else {
				d.FillText(txt, sx, baseY, pf)
			}
		}
		drawSpanDecos := func(pad float32, overrideColor core.Color) {
			if !hasLines {
				return
			}
			if overrideColor != 0 {
				d.Save().SetFillColor(overrideColor)
				defer d.Restore()
			}
			if layout.vertical {
				colX, colW := sx, vertSlotH
				if lineIdx >= 0 && lineIdx < len(layout.Lines) {
					colX = ox + layout.Lines[lineIdx].X
					colW = layout.Lines[lineIdx].Width
				}
				slotY := baseY - vertSlotH*0.5
				if !rotated {
					slotY = baseY - vertSlotH*0.8
				}
				if fx.Underline {
					d.FillRect(colX+colW-pad, slotY-pad, dm.thickness+2*pad, vertSlotH+2*pad)
				}
				if fx.Strike {
					d.FillRect(colX+colW*0.5-dm.thickness*0.5-pad, slotY-pad, dm.thickness+2*pad, vertSlotH+2*pad)
				}
				return
			}
			if spanW <= 0 {
				return
			}
			if fx.Underline {
				d.FillRect(sx-pad, dm.underlineY-pad, spanW+2*pad, dm.thickness+2*pad)
			}
			if fx.Strike {
				d.FillRect(sx-pad, dm.strikeY-pad, spanW+2*pad, dm.thickness+2*pad)
			}
		}
		if hasOutline {
			d.SetStrokeColor(fx.OutlineColor).
				SetLineWidth(fx.Outline * 2).
				SetLineJoin(core.JoinRound)
			drawOp(true)
			drawSpanDecos(fx.Outline, fx.OutlineColor)
			if hasShadow {
				d.SetShadow(core.Transparent, 0, 0, 0)
			}
		}
		drawOp(false)
		drawSpanDecos(0, 0)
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
			lineIdx := 0
			if c.placement >= 0 && c.placement < len(layout.Placements) {
				lineIdx = layout.Placements[c.placement].Line
			}
			if c.style.Effect.Kind != EffectNone {
				if c.placement >= 0 {
					p := layout.Placements[c.placement]
					dx, dy, colOverride := evalPlacementEffect(p, opts.Elapsed)
					px := ox + p.X + dx
					py := oy + p.BaselineY + dy
					if run.rotated {
						px = ox + run.x + dx
						py = oy + run.baselineY + dy
					}
					applyGrad := useGrad && p.Style.Color == 0 && colOverride == nil
					drawPlatformSpan(run.spanText(a, a+1), px, py, p.W, run.font, resolvePlacementColor(p, defColor, colOverride), spanFX, run.rotated, applyGrad, p.Line)
				}
				a++
				continue
			}
			spanColor := resolveStyleColor(c.style, defColor)
			b := a + 1
			for b < len(run.clusters) {
				next := run.clusters[b]
				if !visible(next) || next.style.Effect.Kind != EffectNone || resolveStyleColor(next.style, defColor) != spanColor || mergeTextEffects(defEffects, next.style.Effects) != spanFX || (useGrad && (next.style.Color == 0) != (c.style.Color == 0)) {
					break
				}
				b++
			}
			width := run.clusters[b-1].end - c.start
			x := run.x + c.start
			if run.rtl {
				x = run.x + run.width - run.clusters[b-1].end
			}
			if run.rotated {
				x = run.x
			}
			applyGrad := useGrad && c.style.Color == 0
			drawPlatformSpan(run.spanText(a, b), ox+x, oy+run.baselineY, width, run.font, spanColor, spanFX, run.rotated, applyGrad, lineIdx)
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
		if p.Style.Effect.Kind == EffectPulse && p.Style.Effect.Color == 0 {
			base := resolveStyleColor(p.Style, defaultColor)
			if base != 0 {
				return applyAlphaFactorColor(base, *override)
			}
		}
		return *override
	}
	return resolveStyleColor(p.Style, defaultColor)
}

func applyAlphaFactorColor(base, alphaSource core.Color) core.Color {
	r := uint32((base >> 24) & 0xff)
	g := uint32((base >> 16) & 0xff)
	b := uint32((base >> 8) & 0xff)
	ba := uint32(base & 0xff)
	if base == core.Transparent {
		ba = 0
	}
	sa := uint32(alphaSource & 0xff)
	if alphaSource == core.Transparent {
		sa = 0
	}
	na := (ba*sa + 127) / 255
	return packColor(r, g, b, na)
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
