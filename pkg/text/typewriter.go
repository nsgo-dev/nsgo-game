package text

import (
	"math"
	"strings"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"
)

// EffectKind identifies a per-glyph animation effect.
type EffectKind uint8

const (
	// EffectNone disables per-glyph motion and color overrides.
	EffectNone EffectKind = iota
	// EffectWave displaces glyphs vertically along a smooth sine wave.
	EffectWave
	// EffectShake jitters glyphs deterministically in X and Y.
	EffectShake
	// EffectCustom invokes GlyphEffect.Custom to compute offsets and color overrides.
	EffectCustom
	// EffectRainbow cycles glyph hues smoothly across glyph index and time.
	EffectRainbow
	// EffectPulse smoothly modulates glyph alpha or target color over time.
	EffectPulse
)

// GlyphEffectFunc computes a deterministic per-glyph translation (dx, dy) and
// optional color override for EffectCustom.
type GlyphEffectFunc func(effect GlyphEffect, glyphIndex int, elapsed float32) (dx, dy float32, colorOverride *core.Color)

// GlyphEffect configures a deterministic per-glyph animation effect.
type GlyphEffect struct {
	Kind      EffectKind
	Seed      uint64
	Amplitude float32
	Frequency float32
	Speed     float32
	// Color is an optional tint or target color used by EffectPulse or EffectCustom.
	Color core.Color
	// Saturation and Value configure HSV saturation and brightness in [0, 1] for EffectRainbow.
	Saturation float32
	Value      float32
	// Params holds additional key=value attributes parsed on custom BBCode effect tags.
	Params map[string]string
	// Custom is invoked when Kind == EffectCustom.
	Custom GlyphEffectFunc
}

// EvalGlyphTransform evaluates effect for glyphIndex at time elapsed (in seconds).
//
// The result is completely deterministic for any (effect.Seed, glyphIndex, elapsed)
// tuple and uses pure integer/float math without global RNG state.
func EvalGlyphTransform(effect GlyphEffect, glyphIndex int, elapsed float32) (dx, dy float32, colorOverride *core.Color) {
	switch effect.Kind {
	case EffectWave:
		if effect.Amplitude == 0 {
			return 0, 0, nil
		}
		var seedPhase float64
		if effect.Seed != 0 {
			h := splitmix64(effect.Seed)
			seedPhase = (float64(h>>11) / float64(uint64(1)<<53)) * (2 * math.Pi)
		}
		phase := float64(elapsed)*float64(effect.Speed) + float64(glyphIndex)*float64(effect.Frequency) + seedPhase
		return 0, float32(math.Sin(phase)) * effect.Amplitude, nil

	case EffectShake:
		if effect.Amplitude == 0 {
			return 0, 0, nil
		}
		var step int64
		if effect.Speed != 0 {
			step = int64(math.Floor(float64(elapsed) * float64(effect.Speed)))
		}
		h0 := splitmix64(effect.Seed ^ (uint64(glyphIndex) * 0x9e3779b97f4a7c15) ^ (uint64(step) * 0xbf58476d1ce4e5b9))
		hx := splitmix64(h0 ^ 0x517cc1b727220a95)
		hy := splitmix64(h0 ^ 0x2545f4914f6cdd1d)
		nx := (float64(hx>>11)/float64(uint64(1)<<53))*2.0 - 1.0
		ny := (float64(hy>>11)/float64(uint64(1)<<53))*2.0 - 1.0
		return float32(nx) * effect.Amplitude, float32(ny) * effect.Amplitude, nil

	case EffectCustom:
		if effect.Custom != nil {
			return effect.Custom(effect, glyphIndex, elapsed)
		}
		return 0, 0, nil

	case EffectRainbow:
		freq := effect.Frequency
		if freq == 0 {
			freq = defaultRainbowFreq
		}
		speed := effect.Speed
		if speed == 0 {
			speed = defaultRainbowSpeed
		}
		sat := effect.Saturation
		val := effect.Value
		if sat == 0 && val == 0 {
			sat = defaultRainbowSat
			val = defaultRainbowVal
		}
		var seedPhase float64
		if effect.Seed != 0 {
			h := splitmix64(effect.Seed)
			seedPhase = float64(h>>11) / float64(uint64(1)<<53)
		}
		t := float64(elapsed)
		if math.IsNaN(t) || math.IsInf(t, 0) {
			t = 0
		}
		hue := math.Mod(t*float64(speed)+float64(glyphIndex)*float64(freq)+seedPhase, 1.0)
		if hue < 0 {
			hue += 1.0
		}
		col := hsvToColor(hue, clamp01f64(float64(sat)), clamp01f64(float64(val)))
		return 0, 0, &col

	case EffectPulse:
		freq := effect.Frequency
		if freq == 0 {
			freq = defaultPulseFreq
		}
		speed := effect.Speed
		if speed == 0 {
			speed = 1
		}
		amp := effect.Amplitude
		if amp <= 0 {
			amp = defaultPulseAmp
		}
		if amp > 1 {
			amp = 1
		}
		var seedPhase float64
		if effect.Seed != 0 {
			h := splitmix64(effect.Seed)
			seedPhase = (float64(h>>11) / float64(uint64(1)<<53)) * (2 * math.Pi)
		}
		t := float64(elapsed)
		if math.IsNaN(t) || math.IsInf(t, 0) {
			t = 0
		}
		phase := t*float64(freq)*float64(speed)*(2*math.Pi) + seedPhase
		wave := 0.5 + 0.5*math.Sin(phase)
		factor := (1.0 - float64(amp)) + float64(amp)*wave
		if effect.Color != 0 {
			r := uint32((effect.Color >> 24) & 0xff)
			g := uint32((effect.Color >> 16) & 0xff)
			b := uint32((effect.Color >> 8) & 0xff)
			a := uint32(effect.Color & 0xff)
			if effect.Color == core.Transparent {
				a = 0
			}
			na := uint32(math.Round(float64(a) * factor))
			if na > 255 {
				na = 255
			}
			col := packColor(r, g, b, na)
			return 0, 0, &col
		}
		na := uint32(math.Round(255.0 * factor))
		if na > 255 {
			na = 255
		}
		col := packColor(255, 255, 255, na)
		return 0, 0, &col

	default:
		return 0, 0, nil
	}
}

func clamp01f64(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func hsvToColor(h, s, v float64) core.Color {
	h = math.Mod(h, 1.0)
	if h < 0 {
		h += 1.0
	}
	c := v * s
	hp := h * 6.0
	x := c * (1.0 - math.Abs(math.Mod(hp, 2.0)-1.0))
	var r1, g1, b1 float64
	switch int(math.Floor(hp)) % 6 {
	case 0:
		r1, g1, b1 = c, x, 0
	case 1:
		r1, g1, b1 = x, c, 0
	case 2:
		r1, g1, b1 = 0, c, x
	case 3:
		r1, g1, b1 = 0, x, c
	case 4:
		r1, g1, b1 = x, 0, c
	default:
		r1, g1, b1 = c, 0, x
	}
	m := v - c
	r := uint32(math.Round(clamp01f64(r1+m) * 255.0))
	g := uint32(math.Round(clamp01f64(g1+m) * 255.0))
	b := uint32(math.Round(clamp01f64(b1+m) * 255.0))
	return packColor(r, g, b, 255)
}

func splitmix64(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

type typewriterUnit struct {
	runeVal     rune
	isIcon      bool
	pauseBefore float32
}

// Typewriter reveals a RichText progressively at a deterministic rate while
// tracking elapsed animation time for per-glyph effects.
type Typewriter struct {
	// CharsPerSecond is the reveal rate in units (glyphs or inline icons) per second.
	CharsPerSecond float32
	// PunctuationPause optionally defines step multipliers after punctuation runes
	// (e.g., '.' -> 4.0 waits 3 extra character steps after revealing '.').
	// Use DefaultPunctuationPause() for common dialogue pacing, or leave nil for
	// uniform character timing.
	PunctuationPause map[rune]float32
	// OnReveal is called once as each unit becomes visible. For inline icons, r is 0.
	OnReveal func(glyphIndex int, r rune)
	// OnComplete is called strictly once when all units have been revealed.
	OnComplete func()

	rt        RichText
	units     []typewriterUnit
	visible   int
	elapsed   float64
	budget    float64
	waitTimer float64
	completed bool
	gen       uint64
}

// DefaultPunctuationPause returns a standard dialogue punctuation pause table
// (4x step after sentence terminators, 2x step after clause separators).
func DefaultPunctuationPause() map[rune]float32 {
	return map[rune]float32{
		'.': 4,
		'!': 4,
		'?': 4,
		',': 2,
		';': 2,
		':': 2,
	}
}

// NewTypewriter creates a Typewriter revealing rt at charsPerSecond units per second.
func NewTypewriter(rt RichText, charsPerSecond float32) *Typewriter {
	tw := &Typewriter{
		CharsPerSecond: charsPerSecond,
	}
	tw.Reset(rt)
	return tw
}

// NewTypewriterString parses markup via ParseRich and creates a Typewriter
// revealing it at charsPerSecond units per second.
func NewTypewriterString(markup string, charsPerSecond float32) *Typewriter {
	return NewTypewriter(ParseRich(markup), charsPerSecond)
}

// Reset replaces the typewriter's RichText and resets reveal progress, timers,
// elapsed time, and completion state while preserving speed and callbacks.
func (tw *Typewriter) Reset(rt RichText) {
	if tw == nil {
		return
	}
	tw.rt = rt
	tw.units = buildTypewriterUnitsInto(tw.units[:0], rt)
	tw.visible = 0
	tw.elapsed = 0
	tw.budget = 0
	tw.waitTimer = 0
	tw.completed = false
	tw.gen++
	if len(tw.units) > 0 && tw.units[0].pauseBefore > 0 {
		tw.waitTimer = float64(tw.units[0].pauseBefore)
	}
}

func buildTypewriterUnitsInto(dst []typewriterUnit, rt RichText) []typewriterUnit {
	if len(rt.Tokens) == 0 {
		return dst[:0]
	}
	if cap(dst) < len(rt.Tokens) {
		dst = make([]typewriterUnit, 0, len(rt.Tokens))
	} else {
		dst = dst[:0]
	}
	var pendingPause float32
	for i := 0; i < len(rt.Tokens); i++ {
		tok := rt.Tokens[i]
		switch tok.Kind {
		case TokenPause:
			if tok.PauseSeconds > 0 {
				pendingPause += tok.PauseSeconds
			}
		case TokenGlyph:
			if tok.Rune == '\r' || tok.Rune == '\n' || tok.isTableSep {
				continue
			}
			// Fast path: scan contiguous non-newline glyph run; if pure ASCII,
			// every byte is its own grapheme cluster (no Builder or UAX#29 pass).
			j := i
			allASCII := true
			for j < len(rt.Tokens) && rt.Tokens[j].Kind == TokenGlyph && rt.Tokens[j].Rune != '\r' && rt.Tokens[j].Rune != '\n' && !rt.Tokens[j].isTableSep {
				if rt.Tokens[j].Rune >= utf8.RuneSelf {
					allASCII = false
				}
				j++
			}
			if allASCII {
				for k := i; k < j; k++ {
					dst = append(dst, typewriterUnit{runeVal: rt.Tokens[k].Rune, pauseBefore: pendingPause})
					pendingPause = 0
				}
			} else {
				var b strings.Builder
				b.Grow(j - i)
				for k := i; k < j; k++ {
					b.WriteRune(rt.Tokens[k].Rune)
				}
				for _, cluster := range GraphemeClusters(b.String()) {
					r, _ := utf8.DecodeRuneInString(cluster)
					dst = append(dst, typewriterUnit{runeVal: r, pauseBefore: pendingPause})
					pendingPause = 0
				}
			}
			i = j - 1
		case TokenIcon:
			dst = append(dst, typewriterUnit{
				isIcon:      true,
				pauseBefore: pendingPause,
			})
			pendingPause = 0
		}
	}
	return dst
}

// Update advances the typewriter deterministically by dt seconds.
//
// Elapsed time continues advancing after the text is fully revealed so active
// per-glyph effects ([wave], [shake]) keep animating. OnReveal fires once per
// newly revealed unit and OnComplete fires strictly once when fully revealed.
func (tw *Typewriter) Update(dt float32) {
	if tw == nil || dt <= 0 || math.IsNaN(float64(dt)) || math.IsInf(float64(dt), 0) {
		return
	}
	tw.elapsed += float64(dt)

	if len(tw.units) == 0 {
		tw.fireCompleteOnce()
		return
	}
	if tw.visible >= len(tw.units) {
		tw.fireCompleteOnce()
		return
	}
	if tw.CharsPerSecond <= 0 {
		return
	}

	step := 1.0 / float64(tw.CharsPerSecond)
	eps := 1e-6 * step
	remaining := float64(dt)
	startGen := tw.gen

	for tw.visible < len(tw.units) {
		if tw.waitTimer > 0 {
			if remaining+1e-6*tw.waitTimer < tw.waitTimer {
				tw.waitTimer -= remaining
				remaining = 0
				break
			}
			remaining -= tw.waitTimer
			if remaining < 0 {
				remaining = 0
			}
			tw.waitTimer = 0
		}

		tw.budget += remaining
		remaining = 0

		if tw.budget+eps < step {
			break
		}

		tw.budget -= step
		if tw.budget < 0 {
			tw.budget = 0
		}

		idx := tw.visible
		u := tw.units[idx]
		tw.visible++

		if tw.OnReveal != nil {
			tw.OnReveal(idx, u.runeVal)
			if tw.gen != startGen || tw.completed {
				return
			}
		}

		if tw.visible >= len(tw.units) {
			tw.budget = 0
			tw.waitTimer = 0
			tw.fireCompleteOnce()
			return
		}

		var nextWait float64
		if !u.isIcon && len(tw.PunctuationPause) > 0 {
			if mult, ok := tw.PunctuationPause[u.runeVal]; ok && mult > 1 {
				nextWait += float64(mult-1) * step
			}
		}
		if tw.units[tw.visible].pauseBefore > 0 {
			nextWait += float64(tw.units[tw.visible].pauseBefore)
		}
		if nextWait > 0 {
			tw.waitTimer += nextWait
			if tw.budget > 0 {
				remaining = tw.budget
				tw.budget = 0
			}
		}
	}
}

// Skip immediately reveals all remaining units and invokes OnComplete once if
// it has not already fired.
func (tw *Typewriter) Skip() {
	if tw == nil {
		return
	}
	tw.visible = len(tw.units)
	tw.budget = 0
	tw.waitTimer = 0
	tw.fireCompleteOnce()
}

func (tw *Typewriter) fireCompleteOnce() {
	if tw.completed {
		return
	}
	tw.completed = true
	if tw.OnComplete != nil {
		tw.OnComplete()
	}
}

// RichText returns the Typewriter's parsed RichText.
func (tw *Typewriter) RichText() RichText {
	if tw == nil {
		return RichText{}
	}
	return tw.rt
}

// VisibleCount returns the number of currently revealed units (glyphs and icons).
func (tw *Typewriter) VisibleCount() int {
	if tw == nil {
		return 0
	}
	return tw.visible
}

// TotalCount returns the total number of revealable units (non-newline glyphs and icons).
func (tw *Typewriter) TotalCount() int {
	if tw == nil {
		return 0
	}
	return len(tw.units)
}

// Done reports whether all units have been revealed.
func (tw *Typewriter) Done() bool {
	if tw == nil {
		return true
	}
	return tw.visible >= len(tw.units)
}

// Progress returns the reveal fraction in [0, 1]. For empty text it returns 1.
func (tw *Typewriter) Progress() float32 {
	if tw == nil || len(tw.units) == 0 {
		return 1
	}
	return float32(tw.visible) / float32(len(tw.units))
}

// Elapsed returns the total elapsed time in seconds accumulated via Update.
func (tw *Typewriter) Elapsed() float32 {
	if tw == nil {
		return 0
	}
	return float32(tw.elapsed)
}

// Draw draws only the currently revealed glyphs and inline icons at pos into d,
// keeping the full wrapped layout stable while evaluating per-glyph effects at
// the typewriter's Elapsed time.
//
// When font is nil and opts.SDFFont is set, signed-distance-field rendering is
// used; otherwise when opts.Platform is set, platform-text rendering is used.
func (tw *Typewriter) Draw(d *core.Drawing, font *Font, pos core.Point, opts RichOptions) {
	if tw == nil || d == nil || tw.visible <= 0 || len(tw.rt.Tokens) == 0 || !finite32(opts.Scale) || opts.Scale < 0 || !finite32(opts.Alpha) || opts.Alpha < 0 {
		return
	}
	if opts.Elapsed == 0 {
		opts.Elapsed = tw.Elapsed()
	}
	if font == nil {
		if opts.SDFFont != nil {
			tw.DrawSDF(d, opts.SDFFont, pos, opts)
			return
		}
		if opts.Platform != nil {
			tw.DrawPlatform(d, pos, *opts.Platform, opts)
		}
		return
	}
	layout := LayoutRich(font, tw.rt, opts)
	drawRichLayoutLimit(d, layout, pos, opts, tw.visible)
}

// DrawSDF draws only the currently revealed glyphs and inline icons at pos
// into d using a signed-distance-field font, keeping the full wrapped layout stable.
func (tw *Typewriter) DrawSDF(d *core.Drawing, font *SDFFont, pos core.Point, opts RichOptions) {
	if font == nil {
		font = opts.SDFFont
	}
	if tw == nil || d == nil || font == nil || tw.visible <= 0 || len(tw.rt.Tokens) == 0 || !finite32(opts.Scale) || opts.Scale < 0 || !finite32(opts.Alpha) || opts.Alpha < 0 || !finite32(opts.SDFSize) || opts.SDFSize < 0 {
		return
	}
	if opts.Elapsed == 0 {
		opts.Elapsed = tw.Elapsed()
	}
	layout := LayoutRichSDF(font, tw.rt, opts)
	drawRichLayoutLimit(d, layout, pos, opts, tw.visible)
}

// DrawPlatform draws only the currently revealed glyphs and inline icons at pos
// into d using platform text rendering, keeping the full wrapped layout stable.
func (tw *Typewriter) DrawPlatform(d *core.Drawing, pos core.Point, style PlatformStyle, opts RichOptions) {
	if tw == nil || d == nil || tw.visible <= 0 || len(tw.rt.Tokens) == 0 || style.Alpha < 0 || opts.Alpha < 0 || opts.Scale < 0 {
		return
	}
	if opts.Elapsed == 0 {
		opts.Elapsed = tw.Elapsed()
	}
	layout := LayoutRichPlatform(d, tw.rt, style, opts)
	drawRichLayoutLimit(d, layout, pos, opts, tw.visible)
}
