package text

import (
	"fmt"
	"image"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo/core"
	xfont "golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

const (
	// DefaultDynamicSDFGlyphSize is the default em size in atlas pixels used by DynamicSDFFont.
	DefaultDynamicSDFGlyphSize = 48
	// DefaultDynamicSDFSpread is the default signed-distance spread radius in atlas pixels on each side of a glyph outline.
	DefaultDynamicSDFSpread = 8
	// DefaultDynamicSDFPageSize is the default width and height in pixels of each square atlas page.
	DefaultDynamicSDFPageSize = 512
	// DefaultDynamicSDFMaxPages is the default maximum number of live atlas pages before LRU eviction occurs.
	DefaultDynamicSDFMaxPages = 4

	// MaxDynamicSDFGlyphSize caps DynamicSDFConfig.GlyphSize to keep raster buffers bounded.
	MaxDynamicSDFGlyphSize = 512
	// MaxDynamicSDFSpread caps DynamicSDFConfig.Spread to keep SDF padding bounded.
	MaxDynamicSDFSpread = 64
	// MaxDynamicSDFPageSize caps DynamicSDFConfig.PageSize to prevent unbounded page allocations.
	MaxDynamicSDFPageSize = 2048
	// MaxDynamicSDFMaxPages caps DynamicSDFConfig.MaxPages to keep total atlas memory bounded.
	MaxDynamicSDFMaxPages = 64

	// maxDynamicKernCache bounds cached kerning pair probes so unbounded text streams cannot grow memory forever.
	maxDynamicKernCache = 65536

	softHyphenRune = '\u00AD'
)

var (
	nextDynamicSDFFontID      atomic.Uint64
	nextDynamicSDFPageVersion atomic.Uint64
)

// DynamicSDFConfig configures a runtime TTF/OTF signed-distance-field font created by NewDynamicSDFFont.
// Zero or negative numeric fields fall back to safe defaults; values above package limits are clamped.
type DynamicSDFConfig struct {
	// Face overrides the font face name when non-empty; otherwise the primary font's name table is used.
	Face string
	// GlyphSize is the em size in atlas pixels used to rasterize glyphs; <= 0 defaults to DefaultDynamicSDFGlyphSize (48),
	// capped at MaxDynamicSDFGlyphSize (512).
	GlyphSize int
	// Spread is the signed-distance spread radius in atlas pixels on each side of a glyph outline
	// (SDFFont.DistanceRange is 2*Spread); <= 0 defaults to DefaultDynamicSDFSpread (8), capped at MaxDynamicSDFSpread (64).
	Spread int
	// PageSize is the width and height in pixels of each square atlas page; <= 0 defaults to DefaultDynamicSDFPageSize (512),
	// capped at MaxDynamicSDFPageSize (2048).
	PageSize int
	// MaxPages bounds the number of live atlas pages before the least-recently-used page is evicted and reused;
	// <= 0 defaults to DefaultDynamicSDFMaxPages (4), capped at MaxDynamicSDFMaxPages (64).
	MaxPages int
	// Fallbacks optionally supplies raw TTF/OTF font bytes tried in order when the primary font lacks a rune.
	Fallbacks [][]byte
	// FallbackNotdef, when true, renders the primary font's .notdef glyph for runes absent from the primary
	// and all fallback fonts instead of skipping them.
	FallbackNotdef bool
}

type dynamicFontSource struct {
	sfntFont *sfnt.Font
	face     xfont.Face
	ppem     fixed.Int26_6
	indices  map[rune]sfnt.GlyphIndex
}

type sdfShelf struct {
	y      int
	height int
	x      int
}

type dynamicSDFPage struct {
	id           int
	fp           *fieldPage
	shelves      []sdfShelf
	nextY        int
	runes        []rune
	lastUsed     atomic.Uint64
	revision     uint64
	version      uint64
	evictions    uint64
	cachedImg    *image.RGBA
	cachedImgRev uint64
}

// DynamicSDFFont lazily rasterizes glyphs from TrueType/OpenType font bytes into bounded,
// multi-page signed-distance-field atlases with kerning, fallback font chains, Arabic presentation-form
// shaping, and deterministic LRU page eviction.
//
// DynamicSDFFont is safe for concurrent use by multiple goroutines. Call SDFFont to pass the font anywhere a *SDFFont is accepted (including RichOptions.SDFFont, LayoutRichSDF, DrawRich, and Typewriter). render3d.GPUSDFTextAtlas uploads one snapshot of a page: warm the text with EnsureString before creating it, and create a new atlas when PageRevision changes or PageCount grows.
type DynamicSDFFont struct {
	id       uint64
	cfg      DynamicSDFConfig
	base     int
	glyphSz  int
	spread   int
	pageSize int
	maxPages int

	mu               sync.RWMutex
	clock            atomic.Uint64
	sfntBuf          sfnt.Buffer
	sources          []*dynamicFontSource
	pages            []*dynamicSDFPage
	sdf              *SDFFont
	metrics          map[rune]Glyph
	missing          map[rune]struct{}
	missingInSources map[rune]struct{}
	notdefRunes      map[rune]struct{}
	notdefGlyph      Glyph
	notdefPage       int
	notdefValid      bool
	kernChecked      map[KerningPair]struct{}
	evictionCount    uint64
}

func resolveDynamicSDFConfig(cfg DynamicSDFConfig) DynamicSDFConfig {
	if cfg.GlyphSize <= 0 {
		cfg.GlyphSize = DefaultDynamicSDFGlyphSize
	} else if cfg.GlyphSize > MaxDynamicSDFGlyphSize {
		cfg.GlyphSize = MaxDynamicSDFGlyphSize
	}
	if cfg.Spread <= 0 {
		cfg.Spread = DefaultDynamicSDFSpread
	} else if cfg.Spread > MaxDynamicSDFSpread {
		cfg.Spread = MaxDynamicSDFSpread
	}
	if cfg.PageSize <= 0 {
		cfg.PageSize = DefaultDynamicSDFPageSize
	} else if cfg.PageSize > MaxDynamicSDFPageSize {
		cfg.PageSize = MaxDynamicSDFPageSize
	}
	if cfg.MaxPages <= 0 {
		cfg.MaxPages = DefaultDynamicSDFMaxPages
	} else if cfg.MaxPages > MaxDynamicSDFMaxPages {
		cfg.MaxPages = MaxDynamicSDFMaxPages
	}
	return cfg
}

func newDynamicFontSource(fontData []byte, glyphSize int) (*dynamicFontSource, int, int, string, error) {
	if len(fontData) == 0 {
		return nil, 0, 0, "", fmt.Errorf("empty font data")
	}
	cloned := slices.Clone(fontData)
	sf, err := sfnt.Parse(cloned)
	if err != nil {
		return nil, 0, 0, "", err
	}
	face, err := opentype.NewFace(sf, &opentype.FaceOptions{
		Size:    float64(glyphSize),
		DPI:     72,
		Hinting: xfont.HintingNone,
	})
	if err != nil {
		return nil, 0, 0, "", err
	}
	m := face.Metrics()
	ascent := m.Ascent.Ceil()
	lineHeight := m.Height.Ceil()
	if lineHeight <= 0 {
		lineHeight = (m.Ascent + m.Descent).Ceil()
	}
	if lineHeight <= 0 {
		lineHeight = glyphSize
	}
	var buf sfnt.Buffer
	name, _ := sf.Name(&buf, sfnt.NameIDFull)
	if name == "" {
		name, _ = sf.Name(&buf, sfnt.NameIDFamily)
	}
	src := &dynamicFontSource{
		sfntFont: sf,
		face:     face,
		ppem:     fixed.I(glyphSize),
		indices:  make(map[rune]sfnt.GlyphIndex),
	}
	return src, ascent, lineHeight, name, nil
}

// NewDynamicSDFFont creates a runtime SDF font backed by TrueType/OpenType bytes.
// Missing runes are rasterized lazily into bounded square atlas pages on Measure, Layout,
// Draw, LayoutWorld, DrawWorld, AppendWorldQuads, and rich-text layout/draw calls.
func NewDynamicSDFFont(fontData []byte, cfg DynamicSDFConfig) (*DynamicSDFFont, error) {
	resolved := resolveDynamicSDFConfig(cfg)
	primary, ascent, lineHeight, parsedName, err := newDynamicFontSource(fontData, resolved.GlyphSize)
	if err != nil {
		return nil, fmt.Errorf("text: dynamic sdf font: %w", err)
	}
	faceName := resolved.Face
	if faceName == "" {
		faceName = parsedName
	}

	df := &DynamicSDFFont{
		id:               nextDynamicSDFFontID.Add(1),
		cfg:              resolved,
		base:             ascent,
		glyphSz:          resolved.GlyphSize,
		spread:           resolved.Spread,
		pageSize:         resolved.PageSize,
		maxPages:         resolved.MaxPages,
		sources:          []*dynamicFontSource{primary},
		metrics:          make(map[rune]Glyph),
		missing:          make(map[rune]struct{}),
		missingInSources: make(map[rune]struct{}),
		notdefRunes:      make(map[rune]struct{}),
		notdefPage:       -1,
		kernChecked:      make(map[KerningPair]struct{}),
	}
	df.cfg.Fallbacks = nil
	df.sdf = &SDFFont{
		Face:          faceName,
		Size:          float32(resolved.GlyphSize),
		LineHeight:    float32(lineHeight),
		Base:          float32(ascent),
		Field:         FieldSDF,
		DistanceRange: float32(2 * resolved.Spread),
		Glyphs:        make(map[rune]Glyph),
		Kernings:      make(map[KerningPair]float32),
		pages:         make(map[int]*fieldPage),
		dyn:           df,
	}

	for i, fb := range cfg.Fallbacks {
		if err := df.AddFallback(fb); err != nil {
			return nil, fmt.Errorf("text: dynamic sdf font: fallback %d: %w", i, err)
		}
	}
	return df, nil
}

// AddFallback appends a fallback TrueType/OpenType font tried when the primary font and
// earlier fallbacks lack a requested rune. Previously unresolved or .notdef runes are
// cleared from the miss cache so subsequent calls resolve them from the new fallback.
func (df *DynamicSDFFont) AddFallback(fontData []byte) error {
	if df == nil {
		return fmt.Errorf("text: dynamic sdf font: nil font")
	}
	src, _, _, _, err := newDynamicFontSource(fontData, df.glyphSz)
	if err != nil {
		return err
	}
	df.mu.Lock()
	defer df.mu.Unlock()
	df.sources = append(df.sources, src)
	clear(df.missing)
	clear(df.missingInSources)
	clear(df.kernChecked)
	if len(df.notdefRunes) > 0 {
		for r := range df.notdefRunes {
			delete(df.sdf.Glyphs, r)
			delete(df.metrics, r)
		}
		clear(df.notdefRunes)
	}
	return nil
}

// SDFFont returns the *SDFFont view backed by df. Operations on the returned *SDFFont
// automatically trigger lazy glyph rasterization, kerning lookups, and thread-safe locking.
func (df *DynamicSDFFont) SDFFont() *SDFFont {
	if df == nil {
		return nil
	}
	return df.sdf
}

// Config returns the resolved (defaulted and clamped) configuration of df.
func (df *DynamicSDFFont) Config() DynamicSDFConfig {
	if df == nil {
		return DynamicSDFConfig{}
	}
	return df.cfg
}

// Face returns the font's face name.
func (df *DynamicSDFFont) Face() string {
	if df == nil {
		return ""
	}
	return df.sdf.Face
}

// Size returns the font's em size in atlas pixels.
func (df *DynamicSDFFont) Size() float32 {
	if df == nil {
		return 0
	}
	return df.sdf.Size
}

// LineHeight returns the font's line height in atlas pixels.
func (df *DynamicSDFFont) LineHeight() float32 {
	if df == nil {
		return 0
	}
	return df.sdf.LineHeight
}

// Base returns the distance from the top of a line to the baseline in atlas pixels.
func (df *DynamicSDFFont) Base() float32 {
	if df == nil {
		return 0
	}
	return df.sdf.Base
}

// DistanceRange returns the width of the signed-distance band in atlas pixels (2 * Spread).
func (df *DynamicSDFFont) DistanceRange() float32 {
	if df == nil {
		return 0
	}
	return df.sdf.DistanceRange
}

// PageCount returns the number of currently allocated atlas pages.
func (df *DynamicSDFFont) PageCount() int {
	if df == nil {
		return 0
	}
	df.mu.RLock()
	defer df.mu.RUnlock()
	return len(df.pages)
}

// PageSize returns the pixel dimensions of atlas page ID page, or (0, 0, false) if absent.
func (df *DynamicSDFFont) PageSize(page int) (w, h int, ok bool) {
	if df == nil {
		return 0, 0, false
	}
	df.mu.RLock()
	defer df.mu.RUnlock()
	if page < 0 || page >= len(df.pages) || df.pages[page] == nil {
		return 0, 0, false
	}
	fp := df.pages[page].fp
	return fp.w, fp.h, true
}

// PageRevision returns the monotonic revision of page, incremented on every glyph blit or eviction.
func (df *DynamicSDFFont) PageRevision(page int) uint64 {
	if df == nil {
		return 0
	}
	df.mu.RLock()
	defer df.mu.RUnlock()
	if page < 0 || page >= len(df.pages) || df.pages[page] == nil {
		return 0
	}
	return df.pages[page].revision
}

// PageImage returns an uncompressed straight-alpha *image.NRGBA copy of page's distance field.
func (df *DynamicSDFFont) PageImage(page int) *image.NRGBA {
	if df == nil {
		return nil
	}
	df.mu.RLock()
	defer df.mu.RUnlock()
	if page < 0 || page >= len(df.pages) || df.pages[page] == nil {
		return nil
	}
	return df.sdf.pageImageUnlocked(page)
}

// PageImageSource returns a core.ImageSource for page whose Version bumps whenever a glyph is
// added to the page or the page is evicted and reset. Returned pixel buffers are immutable snapshots.
func (df *DynamicSDFFont) PageImageSource(page int) (core.ImageSource, bool) {
	if df == nil {
		return core.ImageSource{}, false
	}
	df.mu.Lock()
	defer df.mu.Unlock()
	if page < 0 || page >= len(df.pages) || df.pages[page] == nil {
		return core.ImageSource{}, false
	}
	p := df.pages[page]
	if p.cachedImg == nil || p.cachedImgRev != p.revision {
		p.cachedImg = buildPremulPageRGBA(p.fp)
		p.cachedImgRev = p.revision
	}
	return core.ImageSource{
		Pixels:  p.cachedImg,
		Version: p.version,
		Size:    core.Size{Width: core.Points(p.fp.w), Height: core.Points(p.fp.h)},
	}, true
}

// EvictionCount returns the total number of deterministic LRU page evictions performed by df.
func (df *DynamicSDFFont) EvictionCount() uint64 {
	if df == nil {
		return 0
	}
	df.mu.RLock()
	defer df.mu.RUnlock()
	return df.evictionCount
}

// GlyphCount returns the number of glyphs currently resident in df's glyph map.
func (df *DynamicSDFFont) GlyphCount() int {
	if df == nil {
		return 0
	}
	df.mu.RLock()
	defer df.mu.RUnlock()
	return len(df.sdf.Glyphs)
}

// HasGlyph reports whether r is currently resident in df's atlas glyph map without rasterizing it.
func (df *DynamicSDFFont) HasGlyph(r rune) bool {
	if df == nil {
		return false
	}
	df.mu.RLock()
	defer df.mu.RUnlock()
	_, ok := df.sdf.Glyphs[r]
	return ok
}

// CachedGlyphs returns how many resolved CPU glyph images df keeps and their byte size.
func (df *DynamicSDFFont) CachedGlyphs() (count, bytes int) {
	if df == nil {
		return 0, 0
	}
	return df.sdf.CachedGlyphs()
}

// ClearCache drops resolved CPU glyph images without evicting SDF atlas pages.
func (df *DynamicSDFFont) ClearCache() {
	if df == nil {
		return
	}
	df.sdf.ClearCache()
}

// EnsureRunes lazily rasterizes every rune in runes and returns how many resolved to glyphs.
func (df *DynamicSDFFont) EnsureRunes(runes ...rune) int {
	if df == nil || len(runes) == 0 {
		return 0
	}
	df.mu.Lock()
	defer df.mu.Unlock()
	for _, r := range runes {
		df.touchCachedRuneLocked(r)
	}
	resolved := 0
	for _, r := range runes {
		if r == '\r' || r == '\n' {
			continue
		}
		if df.ensureRuneLocked(r) {
			resolved++
		}
	}
	return resolved
}

// EnsureString lazily rasterizes all runes in s (including Arabic presentation forms when
// applicable) and populates kerning pairs for adjacent runes. It returns the number of
// distinct non-control runes in s that resolved to glyphs.
func (df *DynamicSDFFont) EnsureString(s string) int {
	if df == nil || s == "" {
		return 0
	}
	df.mu.Lock()
	defer df.mu.Unlock()
	return df.ensureStringLocked(s, false, OverrunNone, DirectionAuto)
}

// Kerning returns the horizontal kerning adjustment in atlas pixels when second follows first,
// querying sfnt.Font.Kern lazily and caching the result without rasterizing glyphs into atlas pages.
func (df *DynamicSDFFont) Kerning(first, second rune) float32 {
	if df == nil {
		return 0
	}
	pair := KerningPair{First: first, Second: second}
	df.mu.RLock()
	if _, checked := df.kernChecked[pair]; checked {
		v := df.sdf.Kernings[pair]
		df.mu.RUnlock()
		return v
	}
	df.mu.RUnlock()

	df.mu.Lock()
	defer df.mu.Unlock()
	df.ensureKernLocked(first, second)
	return df.sdf.Kernings[pair]
}

// MissingRunes returns the sorted, deduplicated non-control runes in s that neither the
// primary font nor any fallback font provides a glyph for, without rasterizing or evicting
// any atlas pages.
func (df *DynamicSDFFont) MissingRunes(s string) []rune {
	if df == nil {
		return (*Font)(nil).MissingRunes(s)
	}
	if s == "" {
		return nil
	}
	df.mu.Lock()
	defer df.mu.Unlock()
	var seen map[rune]struct{}
	for _, r := range s {
		if unicode.IsControl(r) {
			continue
		}
		if _, _, found := df.findSourceForRuneLocked(r); found {
			continue
		}
		if seen == nil {
			seen = make(map[rune]struct{})
		}
		seen[r] = struct{}{}
	}
	if len(seen) == 0 {
		return nil
	}
	out := make([]rune, 0, len(seen))
	for r := range seen {
		out = append(out, r)
	}
	slices.Sort(out)
	return out
}

// Measure returns the bounding width and height, in points, of s laid out with opts.
func (df *DynamicSDFFont) Measure(s string, opts SDFOptions) core.Size {
	if df == nil || !finite32(opts.Size) || opts.Size < 0 || s == "" {
		return core.Size{}
	}
	vertical := opts.WritingMode == WritingVerticalRL
	df.mu.RLock()
	if df.stringReadyRLocked(s, vertical, opts.Overrun, opts.Direction) {
		df.touchStringRLocked(s, vertical)
		sz := df.sdf.measureUnlocked(s, opts)
		df.mu.RUnlock()
		return sz
	}
	df.mu.RUnlock()

	df.mu.Lock()
	defer df.mu.Unlock()
	df.ensureStringLocked(s, vertical, opts.Overrun, opts.Direction)
	return df.sdf.measureUnlocked(s, opts)
}

// Layout computes glyph placements in points for s starting at (x, y).
func (df *DynamicSDFFont) Layout(s string, x, y float32, opts SDFOptions) []GlyphPlacement {
	if df == nil || !finite32(opts.Size) || opts.Size < 0 || s == "" {
		return nil
	}
	vertical := opts.WritingMode == WritingVerticalRL
	df.mu.RLock()
	if df.stringReadyRLocked(s, vertical, opts.Overrun, opts.Direction) {
		df.touchStringRLocked(s, vertical)
		pl := df.sdf.layoutUnlocked(s, x, y, opts)
		df.mu.RUnlock()
		return pl
	}
	df.mu.RUnlock()

	df.mu.Lock()
	defer df.mu.Unlock()
	df.ensureStringLocked(s, vertical, opts.Overrun, opts.Direction)
	return df.sdf.layoutUnlocked(s, x, y, opts)
}

// Draw lazily rasterizes any missing glyphs of s and draws s at (x, y) into d.
func (df *DynamicSDFFont) Draw(d *core.Drawing, s string, x, y float32, opts SDFOptions) {
	if df == nil || d == nil || s == "" || !finite32(opts.Size) || !finite32(opts.Alpha) || opts.Size < 0 || opts.Alpha < 0 {
		return
	}
	vertical := opts.WritingMode == WritingVerticalRL
	df.mu.RLock()
	if df.stringReadyRLocked(s, vertical, opts.Overrun, opts.Direction) {
		df.touchStringRLocked(s, vertical)
		df.sdf.drawUnlocked(d, s, x, y, opts)
		df.mu.RUnlock()
		return
	}
	df.mu.RUnlock()

	df.mu.Lock()
	defer df.mu.Unlock()
	df.ensureStringLocked(s, vertical, opts.Overrun, opts.Direction)
	df.sdf.drawUnlocked(d, s, x, y, opts)
}

// LayoutWorld projects t through view onto viewport, lazily rasterizing missing glyphs.
func (df *DynamicSDFFont) LayoutWorld(view WorldView, viewport core.Bounds, t WorldText) (WorldLayout, bool) {
	if df == nil {
		return WorldLayout{Options: t.Options}, false
	}
	if view == (WorldView{}) || t.Text == "" || !finite32(t.Options.Alpha) || t.Options.Alpha < 0 || viewport.Size.Width <= 0 || viewport.Size.Height <= 0 {
		return WorldLayout{Options: t.Options}, false
	}
	vertical := t.Options.WritingMode == WritingVerticalRL
	df.mu.RLock()
	if df.stringReadyRLocked(t.Text, vertical, t.Options.Overrun, t.Options.Direction) {
		df.touchStringRLocked(t.Text, vertical)
		wl, ok := df.sdf.layoutWorldUnlocked(view, viewport, t)
		df.mu.RUnlock()
		return wl, ok
	}
	df.mu.RUnlock()

	df.mu.Lock()
	defer df.mu.Unlock()
	df.ensureStringLocked(t.Text, vertical, t.Options.Overrun, t.Options.Direction)
	return df.sdf.layoutWorldUnlocked(view, viewport, t)
}

// DrawLayout draws a previously projected WorldLayout into d, re-rasterizing each glyph
// on demand if its atlas page was evicted since LayoutWorld ran.
func (df *DynamicSDFFont) DrawLayout(d *core.Drawing, l WorldLayout) {
	if df == nil || d == nil || len(l.Glyphs) == 0 || !finite32(l.Options.Alpha) || l.Options.Alpha < 0 {
		return
	}
	df.mu.Lock()
	defer df.mu.Unlock()
	df.sdf.drawLayoutUnlocked(d, l)
}

// DrawWorld projects t through view onto viewport and draws it into d.
func (df *DynamicSDFFont) DrawWorld(d *core.Drawing, view WorldView, viewport core.Bounds, t WorldText) {
	if df == nil || d == nil || view == (WorldView{}) || t.Text == "" || !finite32(t.Options.Alpha) || t.Options.Alpha < 0 || viewport.Size.Width <= 0 || viewport.Size.Height <= 0 {
		return
	}
	vertical := t.Options.WritingMode == WritingVerticalRL
	df.mu.RLock()
	if df.stringReadyRLocked(t.Text, vertical, t.Options.Overrun, t.Options.Direction) {
		df.touchStringRLocked(t.Text, vertical)
		if wl, ok := df.sdf.layoutWorldUnlocked(view, viewport, t); ok {
			df.sdf.drawLayoutUnlocked(d, wl)
		}
		df.mu.RUnlock()
		return
	}
	df.mu.RUnlock()

	df.mu.Lock()
	defer df.mu.Unlock()
	df.ensureStringLocked(t.Text, vertical, t.Options.Overrun, t.Options.Direction)
	if wl, ok := df.sdf.layoutWorldUnlocked(view, viewport, t); ok {
		df.sdf.drawLayoutUnlocked(d, wl)
	}
}

// AppendWorldQuads lazily rasterizes missing glyphs of t and appends WorldQuad records to dst.
func (df *DynamicSDFFont) AppendWorldQuads(dst []WorldQuad, view WorldView, t WorldText) []WorldQuad {
	if df == nil || t.Text == "" {
		return dst
	}
	vertical := t.Options.WritingMode == WritingVerticalRL
	df.mu.RLock()
	if df.stringReadyRLocked(t.Text, vertical, t.Options.Overrun, t.Options.Direction) {
		df.touchStringRLocked(t.Text, vertical)
		out := df.sdf.appendWorldQuadsUnlocked(dst, view, t)
		df.mu.RUnlock()
		return out
	}
	df.mu.RUnlock()

	df.mu.Lock()
	defer df.mu.Unlock()
	df.ensureStringLocked(t.Text, vertical, t.Options.Overrun, t.Options.Direction)
	return df.sdf.appendWorldQuadsUnlocked(dst, view, t)
}

// LayoutRich lays out rt using df's dynamic SDF font and opts.
func (df *DynamicSDFFont) LayoutRich(rt RichText, opts RichOptions) RichLayout {
	if df == nil {
		return RichLayout{}
	}
	return LayoutRichSDF(df.sdf, rt, opts)
}

// DrawRich lays out and draws rt at pos into d using df's dynamic SDF font and opts.
func (df *DynamicSDFFont) DrawRich(d *core.Drawing, rt RichText, pos core.Point, opts RichOptions) {
	if df == nil {
		return
	}
	DrawRichSDF(d, df.sdf, rt, pos, opts)
}

// --- Internal helpers ---

// metricsLayoutFontLocked returns a *Font backed by df.metrics (which persists across LRU
// page evictions) so Measure/Layout/LayoutWorld/LayoutRichSDF never drop glyphs when a string
// exceeds MaxPages.
func (df *DynamicSDFFont) metricsLayoutFontLocked() *Font {
	return &Font{
		Face:       df.sdf.Face,
		Size:       df.sdf.Size,
		LineHeight: df.sdf.LineHeight,
		Base:       df.sdf.Base,
		Glyphs:     df.metrics,
		Kernings:   df.sdf.Kernings,
		missing:    &df.sdf.missing,
	}
}

func (df *DynamicSDFFont) touchPageRLocked(page int) {
	if page >= 0 && page < len(df.pages) && df.pages[page] != nil {
		df.pages[page].lastUsed.Store(df.clock.Add(1))
	}
}

func (df *DynamicSDFFont) touchCachedRuneLocked(r rune) {
	if g, ok := df.sdf.Glyphs[r]; ok && g.Frame.W > 0 && g.Frame.H > 0 {
		df.touchPageRLocked(g.Page)
	}
}

func (df *DynamicSDFFont) runeReadyRLocked(r rune) bool {
	if r == '\r' || r == '\n' {
		return true
	}
	if _, ok := df.sdf.Glyphs[r]; ok {
		return true
	}
	_, miss := df.missing[r]
	return miss
}

func (df *DynamicSDFFont) verticalFormReadyRLocked(vf rune) bool {
	if _, absent := df.missingInSources[vf]; absent {
		return true
	}
	return df.runeReadyRLocked(vf)
}

func mirrorPairedBracket(r rune) (rune, bool) {
	switch r {
	case '(':
		return ')', true
	case ')':
		return '(', true
	case '[':
		return ']', true
	case ']':
		return '[', true
	case '{':
		return '}', true
	case '}':
		return '{', true
	case '<':
		return '>', true
	case '>':
		return '<', true
	case '«':
		return '»', true
	case '»':
		return '«', true
	case '‹':
		return '›', true
	case '›':
		return '‹', true
	default:
		return 0, false
	}
}

func mayMirrorBrackets(s string, dir RichDirection) bool {
	if dir == DirectionRTL {
		return true
	}
	for _, r := range s {
		// Any Hebrew, Arabic, Syriac, Thaana, or RTL presentation-form code point can
		// produce an odd BiDi embedding level where l10n.VisualOrder mirrors paired brackets.
		if r >= 0x0590 {
			if dir == DirectionAuto && l10n.TextDirection(s) == l10n.DirRTL {
				return true
			}
			if (r >= 0x0590 && r <= 0x08FF) || (r >= 0xFB1D && r <= 0xFDFF) || (r >= 0xFE70 && r <= 0xFEFF) || r == 0x200F || r == 0x202B || r == 0x202E || r == 0x2067 {
				return true
			}
		}
	}
	return false
}

func (df *DynamicSDFFont) stringReadyRLocked(s string, vertical bool, overrun Overrun, dir RichDirection) bool {
	if hasArabicFormLetters(s) {
		return false
	}
	if overrun == OverrunEllipsis || overrun == OverrunWordEllipsis {
		if !df.runeReadyRLocked('…') || !df.runeReadyRLocked('.') {
			return false
		}
	}
	mirror := mayMirrorBrackets(s, dir)
	var prev rune
	hasPrev := false
	for _, r := range s {
		if r == '\r' || r == '\n' {
			hasPrev = false
			continue
		}
		if r == '\t' {
			if !df.runeReadyRLocked(' ') {
				return false
			}
			hasPrev = false
			continue
		}
		if r == softHyphenRune {
			if !df.runeReadyRLocked('-') {
				return false
			}
		}
		if !df.runeReadyRLocked(r) {
			return false
		}
		if mirror {
			if m, ok := mirrorPairedBracket(r); ok && !df.runeReadyRLocked(m) {
				return false
			}
		}
		if vertical {
			if vf, ok := verticalPresentationForm(r); ok && !df.verticalFormReadyRLocked(vf) {
				return false
			}
		}
		if hasPrev {
			if _, ok := df.kernChecked[KerningPair{First: prev, Second: r}]; !ok {
				return false
			}
		}
		prev = r
		hasPrev = true
	}
	if mirror {
		return df.forEachVisualKernPairRLocked(s, dir, func(first, second rune) bool {
			_, ok := df.kernChecked[KerningPair{First: first, Second: second}]
			return ok
		})
	}
	return true
}

// forEachVisualKernPairRLocked calls fn with the adjacent rune pairs layout kerns in visual order when s may be reordered (see mayMirrorBrackets): each paragraph's pairs in the visual order its base direction under dir gives, and each logical pair reversed with paired brackets mirrored, which covers lines wrapped inside a right-to-left run. It stops at the first pair for which fn returns false and reports whether fn accepted every pair.
func (df *DynamicSDFFont) forEachVisualKernPairRLocked(s string, dir RichDirection, fn func(first, second rune) bool) bool {
	lf := df.metricsLayoutFontLocked()
	for _, para := range strings.Split(s, "\n") {
		para = strings.TrimSuffix(para, "\r")
		if para == "" {
			continue
		}
		var prev rune
		hasPrev := false
		for _, r := range lf.visualLineDir(para, resolveBaseDirection(dir, l10n.TextDirection(para))) {
			if r == '\t' {
				hasPrev = false
				continue
			}
			if hasPrev && !fn(prev, r) {
				return false
			}
			prev, hasPrev = r, true
		}
		hasPrev = false
		for _, r := range para {
			if r == '\t' {
				hasPrev = false
				continue
			}
			if m, ok := mirrorPairedBracket(r); ok {
				r = m
			}
			if hasPrev && !fn(r, prev) {
				return false
			}
			prev, hasPrev = r, true
		}
	}
	return true
}

func (df *DynamicSDFFont) touchStringRLocked(s string, vertical bool) {
	for _, r := range s {
		if g, ok := df.sdf.Glyphs[r]; ok && g.Frame.W > 0 && g.Frame.H > 0 {
			df.touchPageRLocked(g.Page)
		}
		if vertical {
			if vf, ok := verticalPresentationForm(r); ok {
				if g, has := df.sdf.Glyphs[vf]; has && g.Frame.W > 0 && g.Frame.H > 0 {
					df.touchPageRLocked(g.Page)
				}
			}
		}
	}
}

func (df *DynamicSDFFont) glyphIndexLocked(src *dynamicFontSource, r rune) sfnt.GlyphIndex {
	if gi, ok := src.indices[r]; ok {
		return gi
	}
	gi, err := src.sfntFont.GlyphIndex(&df.sfntBuf, r)
	if err != nil {
		gi = 0
	}
	src.indices[r] = gi
	return gi
}

func (df *DynamicSDFFont) findSourceForRuneLocked(r rune) (int, sfnt.GlyphIndex, bool) {
	if _, absent := df.missingInSources[r]; absent {
		return -1, 0, false
	}
	for i, src := range df.sources {
		if gi := df.glyphIndexLocked(src, r); gi != 0 {
			return i, gi, true
		}
	}
	df.missingInSources[r] = struct{}{}
	return -1, 0, false
}

func (df *DynamicSDFFont) hasRuneInSourcesLocked(r rune) bool {
	_, _, ok := df.findSourceForRuneLocked(r)
	return ok
}

func (df *DynamicSDFFont) ensureStringLocked(s string, vertical bool, overrun Overrun, dir RichDirection) int {
	mirror := mayMirrorBrackets(s, dir)

	// First touch all already-resident runes so LRU preserves glyphs needed by this string
	// if missing runes in the same string trigger page eviction.
	for _, r := range s {
		df.touchCachedRuneLocked(r)
		if r == softHyphenRune {
			df.touchCachedRuneLocked('-')
		}
		if mirror {
			if m, ok := mirrorPairedBracket(r); ok {
				df.touchCachedRuneLocked(m)
			}
		}
		if vertical {
			if vf, ok := verticalPresentationForm(r); ok {
				df.touchCachedRuneLocked(vf)
			}
		}
	}

	hasArabic := hasArabicFormLetters(s)
	if hasArabic {
		hasLam := strings.ContainsRune(s, arabicLam)
		for _, r := range s {
			forms, ok := lookupArabicForms(r)
			if !ok {
				continue
			}
			for _, f := range forms {
				if f != 0 {
					df.touchCachedRuneLocked(f)
				}
			}
			if hasLam {
				if lig, ok := lamAlefLigature(r); ok {
					df.touchCachedRuneLocked(lig[0])
					df.touchCachedRuneLocked(lig[1])
				}
			}
		}
	}

	if overrun == OverrunEllipsis || overrun == OverrunWordEllipsis {
		df.ensureRuneLocked('…')
		df.ensureRuneLocked('.')
	}

	seen := make(map[rune]struct{})
	resolved := 0
	var prev rune
	hasPrev := false
	for _, r := range s {
		if r == '\r' || r == '\n' {
			hasPrev = false
			continue
		}
		if r == '\t' {
			df.ensureRuneLocked(' ')
			hasPrev = false
			continue
		}
		if r == softHyphenRune {
			df.ensureRuneLocked('-')
		}
		ok := df.ensureRuneLocked(r)
		if _, dup := seen[r]; !dup {
			seen[r] = struct{}{}
			if ok {
				resolved++
			}
		}
		if mirror {
			if m, hasMirror := mirrorPairedBracket(r); hasMirror {
				df.ensureRuneLocked(m)
			}
		}
		if vertical {
			if vf, hasVF := verticalPresentationForm(r); hasVF && df.hasRuneInSourcesLocked(vf) {
				df.ensureRuneLocked(vf)
			}
		}
		if hasPrev {
			df.ensureKernLocked(prev, r)
		}
		prev = r
		hasPrev = true
	}

	if hasArabic {
		hasLam := strings.ContainsRune(s, arabicLam)
		for _, r := range s {
			forms, ok := lookupArabicForms(r)
			if !ok {
				continue
			}
			// Ensure presentation forms when the font chain supplies them so shapeArabicForms
			// joins Arabic letters and lam-alef ligatures identically to pre-baked SDF fonts.
			allJoin := forms[formFinal] != 0
			for _, f := range forms[formFinal:] {
				if f != 0 && !df.hasRuneInSourcesLocked(f) {
					allJoin = false
					break
				}
			}
			if allJoin {
				for _, f := range forms {
					if f != 0 && df.hasRuneInSourcesLocked(f) {
						df.ensureRuneLocked(f)
					}
				}
			} else if forms[formIsolated] != 0 && df.hasRuneInSourcesLocked(forms[formIsolated]) {
				df.ensureRuneLocked(forms[formIsolated])
			}
			if hasLam {
				if lig, ok := lamAlefLigature(r); ok {
					if df.hasRuneInSourcesLocked(lig[0]) {
						df.ensureRuneLocked(lig[0])
					}
					if df.hasRuneInSourcesLocked(lig[1]) {
						df.ensureRuneLocked(lig[1])
					}
				}
			}
		}
		// Populate kerning pairs for shaped Arabic lines as well.
		lf := df.metricsLayoutFontLocked()
		for _, line := range strings.Split(s, "\n") {
			shaped := lf.shapeArabicLine(line)
			var p rune
			hp := false
			for _, r := range shaped {
				if hp {
					df.ensureKernLocked(p, r)
				}
				p = r
				hp = true
			}
		}
	}

	if mirror {
		// Layout kerns each line in visual order, so a right-to-left run needs its pairs reversed and its brackets mirrored.
		df.forEachVisualKernPairRLocked(s, dir, func(first, second rune) bool {
			df.ensureKernLocked(first, second)
			return true
		})
	}

	return resolved
}

func (df *DynamicSDFFont) ensureKernLocked(first, second rune) {
	pair := KerningPair{First: first, Second: second}
	if _, ok := df.kernChecked[pair]; ok {
		return
	}
	src1, gi1, ok1 := df.findSourceForRuneLocked(first)
	src2, gi2, ok2 := df.findSourceForRuneLocked(second)
	if len(df.kernChecked) >= maxDynamicKernCache {
		clear(df.kernChecked)
	}
	df.kernChecked[pair] = struct{}{}

	if !ok1 || !ok2 || src1 != src2 || src1 < 0 || src1 >= len(df.sources) || gi1 == 0 || gi2 == 0 {
		return
	}
	src := df.sources[src1]
	k, err := src.sfntFont.Kern(&df.sfntBuf, gi1, gi2, src.ppem, xfont.HintingNone)
	if err != nil || k == 0 {
		return
	}
	df.sdf.Kernings[pair] = float32(k) / 64.0
}

func (df *DynamicSDFFont) ensureRuneLocked(r rune) bool {
	if g, ok := df.sdf.Glyphs[r]; ok {
		if g.Frame.W > 0 && g.Frame.H > 0 {
			df.touchPageRLocked(g.Page)
		}
		return true
	}
	if _, miss := df.missing[r]; miss {
		return false
	}

	srcIdx, _, found := df.findSourceForRuneLocked(r)
	if !found {
		if !df.cfg.FallbackNotdef {
			df.missing[r] = struct{}{}
			return false
		}
		return df.ensureNotdefLocked(r)
	}

	g, ok := df.rasterizeFromSourceLocked(r, df.sources[srcIdx], true)
	if !ok {
		df.missing[r] = struct{}{}
		return false
	}
	df.sdf.Glyphs[r] = g
	df.metrics[r] = g
	return true
}

func (df *DynamicSDFFont) ensureNotdefLocked(r rune) bool {
	if df.notdefValid {
		g := df.notdefGlyph
		g.ID = r
		g.Frame.Name = glyphFrameName(r)
		df.sdf.Glyphs[r] = g
		df.metrics[r] = g
		df.notdefRunes[r] = struct{}{}
		if g.Frame.W > 0 && g.Frame.H > 0 {
			df.touchPageRLocked(g.Page)
		}
		return true
	}
	// Rasterize .notdef once from the primary font (GlyphIndex(r) == 0). If the primary font's
	// .notdef has no visible ink (as in Go fonts), fall back to U+FFFD if any font provides it.
	g, ok := df.rasterizeFromSourceLocked(r, df.sources[0], false)
	if !ok || g.Frame.W == 0 || g.Frame.H == 0 {
		if srcIdx, _, found := df.findSourceForRuneLocked('\uFFFD'); found {
			if rg, rok := df.rasterizeFromSourceLocked('\uFFFD', df.sources[srcIdx], false); rok && rg.Frame.W > 0 && rg.Frame.H > 0 {
				g, ok = rg, true
			}
		}
	}
	if !ok {
		df.missing[r] = struct{}{}
		return false
	}
	df.notdefGlyph = g
	df.notdefValid = true
	if g.Frame.W > 0 && g.Frame.H > 0 {
		df.notdefPage = g.Page
	} else {
		df.notdefPage = -1
	}
	g.ID = r
	g.Frame.Name = glyphFrameName(r)
	df.sdf.Glyphs[r] = g
	df.metrics[r] = g
	df.notdefRunes[r] = struct{}{}
	return true
}

func (df *DynamicSDFFont) rasterizeFromSourceLocked(r rune, src *dynamicFontSource, trackOnPage bool) (Glyph, bool) {
	dr, mask, maskp, adv, ok := src.face.Glyph(fixed.P(0, df.base), r)
	if !ok {
		return Glyph{}, false
	}
	xAdv := float32(adv) / 64.0
	w, h := dr.Dx(), dr.Dy()
	if w <= 0 || h <= 0 || mask == nil {
		g := Glyph{
			ID:       r,
			XAdvance: xAdv,
			Page:     0,
		}
		g.Frame.Name = glyphFrameName(r)
		return g, true
	}

	// Copy alpha mask out before any subsequent face.Glyph call reuses the mask buffer.
	rawAlpha := extractMaskAlpha(mask, maskp, w, h)
	pad := df.spread
	inkW, inkH := w, h
	xOff := float32(dr.Min.X - pad)
	yOff := float32(dr.Min.Y - pad)

	if inkW+2*pad > df.pageSize || inkH+2*pad > df.pageSize {
		maxInk := df.pageSize - 2*pad
		if maxInk < 1 {
			// Spread alone exceeds pageSize; keep advance cleanly without risking an eviction loop.
			g := Glyph{
				ID:       r,
				XAdvance: xAdv,
				Page:     0,
			}
			g.Frame.Name = glyphFrameName(r)
			return g, true
		}
		scale := min(float64(maxInk)/float64(inkW), float64(maxInk)/float64(inkH))
		nw := max(1, min(maxInk, int(math.Floor(float64(inkW)*scale))))
		nh := max(1, min(maxInk, int(math.Floor(float64(inkH)*scale))))
		rawAlpha = downsampleAlpha(rawAlpha, inkW, inkH, nw, nh)
		xOff = float32(dr.Min.X) + float32(inkW-nw)*0.5 - float32(pad)
		yOff = float32(dr.Min.Y) + float32(inkH-nh)*0.5 - float32(pad)
		inkW, inkH = nw, nh
	}

	cellW := inkW + 2*pad
	cellH := inkH + 2*pad
	padded := make([]uint8, cellW*cellH)
	for yy := range inkH {
		copy(padded[(yy+pad)*cellW+pad:], rawAlpha[yy*inkW:(yy+1)*inkW])
	}
	sdf := GenerateSDF(padded, cellW, cellH, pad)
	if len(sdf) < cellW*cellH {
		return Glyph{}, false
	}

	page, slotX, slotY, allocOK := df.allocSlotLocked(cellW, cellH)
	if !allocOK {
		return Glyph{}, false
	}

	// Blit single-channel SDF cell into page's fieldPage.
	for yy := range cellH {
		dstOff := (slotY+yy)*page.fp.w + slotX
		srcOff := yy * cellW
		copy(page.fp.pix[dstOff:dstOff+cellW], sdf[srcOff:srcOff+cellW])
	}
	if trackOnPage {
		page.runes = append(page.runes, r)
	}
	page.revision++
	page.fp.rev = page.revision
	page.version = nextDynamicSDFPageVersion.Add(1)
	page.lastUsed.Store(df.clock.Add(1))

	g := Glyph{
		ID:       r,
		XOffset:  xOff,
		YOffset:  yOff,
		XAdvance: xAdv,
		Page:     page.id,
	}
	g.Frame.Name = glyphFrameName(r)
	g.Frame.X = float32(slotX)
	g.Frame.Y = float32(slotY)
	g.Frame.W = float32(cellW)
	g.Frame.H = float32(cellH)
	g.Frame.Width = float32(cellW)
	g.Frame.Height = float32(cellH)
	return g, true
}

func extractMaskAlpha(mask image.Image, maskp image.Point, w, h int) []uint8 {
	out := make([]uint8, w*h)
	if a, ok := mask.(*image.Alpha); ok {
		for yy := range h {
			off := a.PixOffset(maskp.X, maskp.Y+yy)
			copy(out[yy*w:(yy+1)*w], a.Pix[off:off+w])
		}
		return out
	}
	for yy := range h {
		row := yy * w
		for xx := range w {
			_, _, _, av := mask.At(maskp.X+xx, maskp.Y+yy).RGBA()
			out[row+xx] = uint8(av >> 8)
		}
	}
	return out
}

func downsampleAlpha(src []uint8, sw, sh, dw, dh int) []uint8 {
	dst := make([]uint8, dw*dh)
	for dy := range dh {
		y0 := dy * sh / dh
		y1 := (dy + 1) * sh / dh
		if y1 <= y0 {
			y1 = min(y0+1, sh)
		}
		for dx := range dw {
			x0 := dx * sw / dw
			x1 := (dx + 1) * sw / dw
			if x1 <= x0 {
				x1 = min(x0+1, sw)
			}
			var sum, count uint32
			for yy := y0; yy < y1; yy++ {
				row := yy * sw
				for xx := x0; xx < x1; xx++ {
					sum += uint32(src[row+xx])
					count++
				}
			}
			if count > 0 {
				dst[dy*dw+dx] = uint8((sum + count/2) / count)
			}
		}
	}
	return dst
}

// allocSlotLocked allocates a (cellW x cellH) rectangle in an existing page, a new page up to
// maxPages, or by evicting the deterministic least-recently-used page when at capacity.
func (df *DynamicSDFFont) allocSlotLocked(cellW, cellH int) (*dynamicSDFPage, int, int, bool) {
	if cellW <= 0 || cellH <= 0 || cellW > df.pageSize || cellH > df.pageSize {
		return nil, 0, 0, false
	}
	allocW := min(cellW+1, df.pageSize)
	allocH := min(cellH+1, df.pageSize)

	// 1. Try existing pages in deterministic ascending page-ID order.
	for _, p := range df.pages {
		if x, y, ok := packOnPage(p, allocW, allocH); ok {
			return p, x, y, true
		}
	}

	// 2. Grow a new page if below MaxPages.
	if len(df.pages) < df.maxPages {
		p := df.newPageLocked()
		if x, y, ok := packOnPage(p, allocW, allocH); ok {
			return p, x, y, true
		}
		return nil, 0, 0, false
	}

	// 3. Evict the deterministic LRU page (lowest lastUsed; tie-break by lowest page ID).
	victim := df.selectLRUVictimLocked()
	if victim == nil {
		return nil, 0, 0, false
	}
	df.evictPageLocked(victim)
	if x, y, ok := packOnPage(victim, allocW, allocH); ok {
		return victim, x, y, true
	}
	return nil, 0, 0, false
}

func (df *DynamicSDFFont) newPageLocked() *dynamicSDFPage {
	id := len(df.pages)
	fp := &fieldPage{
		w:        df.pageSize,
		h:        df.pageSize,
		channels: 1,
		pix:      make([]uint8, df.pageSize*df.pageSize),
		rev:      1,
		gen:      1,
	}
	p := &dynamicSDFPage{
		id:       id,
		fp:       fp,
		revision: 1,
		version:  nextDynamicSDFPageVersion.Add(1),
	}
	p.lastUsed.Store(df.clock.Add(1))
	df.pages = append(df.pages, p)
	df.sdf.pages[id] = fp
	return p
}

func (df *DynamicSDFFont) selectLRUVictimLocked() *dynamicSDFPage {
	var victim *dynamicSDFPage
	var bestTime uint64
	for _, p := range df.pages {
		if p == nil {
			continue
		}
		t := p.lastUsed.Load()
		if victim == nil || t < bestTime || (t == bestTime && p.id < victim.id) {
			victim = p
			bestTime = t
		}
	}
	return victim
}

func (df *DynamicSDFFont) evictPageLocked(p *dynamicSDFPage) {
	for _, r := range p.runes {
		if g, ok := df.sdf.Glyphs[r]; ok && g.Page == p.id {
			delete(df.sdf.Glyphs, r)
		}
		if m, ok := df.metrics[r]; ok && m.Page == p.id {
			m.Page = -1
			m.Frame.X = 0
			m.Frame.Y = 0
			df.metrics[r] = m
		}
	}
	if df.notdefValid && df.notdefPage == p.id {
		for r := range df.notdefRunes {
			delete(df.sdf.Glyphs, r)
			if m, ok := df.metrics[r]; ok && m.Page == p.id {
				m.Page = -1
				m.Frame.X = 0
				m.Frame.Y = 0
				df.metrics[r] = m
			}
		}
		clear(df.notdefRunes)
		df.notdefValid = false
		df.notdefPage = -1
	}
	clear(p.fp.pix)
	p.shelves = p.shelves[:0]
	p.nextY = 0
	p.runes = p.runes[:0]
	p.revision++
	p.fp.rev = p.revision
	p.fp.gen++
	p.version = nextDynamicSDFPageVersion.Add(1)
	p.evictions++
	p.cachedImg = nil
	p.cachedImgRev = 0
	p.lastUsed.Store(df.clock.Add(1))
	df.evictionCount++
	df.sdf.invalidatePageCache(p.id)
}

// packOnPage packs a (w x h) block into p using deterministic best-height-fit shelf packing.
func packOnPage(p *dynamicSDFPage, w, h int) (int, int, bool) {
	if p == nil || w <= 0 || h <= 0 || w > p.fp.w || h > p.fp.h {
		return 0, 0, false
	}
	// First pass: look for a tight-fitting shelf (waste <= h) to avoid tall shelves eating short glyphs.
	bestIdx := -1
	bestWaste := math.MaxInt
	for i := range p.shelves {
		s := &p.shelves[i]
		if s.height >= h && p.fp.w-s.x >= w {
			waste := s.height - h
			if waste <= h && waste < bestWaste {
				bestWaste = waste
				bestIdx = i
			}
		}
	}
	if bestIdx >= 0 {
		s := &p.shelves[bestIdx]
		x, y := s.x, s.y
		s.x += w
		return x, y, true
	}

	// Second pass: open a new shelf if vertical space remains.
	if p.nextY+h <= p.fp.h {
		y := p.nextY
		p.shelves = append(p.shelves, sdfShelf{y: y, height: h, x: w})
		p.nextY += h
		return 0, y, true
	}

	// Third pass: fall back to any existing shelf with enough height and remaining width.
	bestIdx = -1
	bestWaste = math.MaxInt
	for i := range p.shelves {
		s := &p.shelves[i]
		if s.height >= h && p.fp.w-s.x >= w {
			waste := s.height - h
			if waste < bestWaste {
				bestWaste = waste
				bestIdx = i
			}
		}
	}
	if bestIdx >= 0 {
		s := &p.shelves[bestIdx]
		x, y := s.x, s.y
		s.x += w
		return x, y, true
	}

	return 0, 0, false
}
