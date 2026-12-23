package flash

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
)

// Thresholds of WCAG 2.2's general flash and red flash definitions and the analyzer's defaults.
const (
	// GeneralDelta is a general flash transition's least change in relative luminance: 10% of the maximum, 1.0.
	GeneralDelta = 0.10
	// DarkerLimit is the relative luminance the darker state of a general flash transition must be below.
	DarkerLimit = 0.80
	// RedRatio is the least R/(R+G+B), on linear components, of a saturated red.
	RedRatio = 0.8
	// RedChromaDelta is the CIE 1976 u'v' chromaticity distance a WCAG 2.2 red flash transition must exceed.
	RedChromaDelta = 0.2
	// RedExcessDelta is the change in red excess max(0, R-G-B), on linear components, a WCAG 2.0 red flash transition must exceed: 20 on WCAG 2.0's scale of 320.
	RedExcessDelta = 20.0 / 320
	// MaxFlashes is the most flashes allowed in any one second.
	MaxFlashes = 3
	// DefaultArea is the default area limit: 25% of the frame under ViewingTV (ITU-R BT.1702), or of a 10 degree field, 0.006 steradians, under ViewingDesktop (WCAG 2.2).
	DefaultArea = 0.25
	// DefaultFrameRate is the frame rate Add assumes when Options.FrameRate is zero.
	DefaultFrameRate = 60
	// DefaultGrid is the default number of analysis cells along a frame's longer side.
	DefaultGrid = 160
	// MaxGrid bounds Options.Grid.
	MaxGrid = 1024
	// MinPatternPairs is the fewest light-dark stripe pairs of a pattern: "more than five".
	MinPatternPairs = 6
)

// minTransitions is the transitions in a window that make more than MaxFlashes flashes.
const minTransitions = 2*MaxFlashes + 1

// timeEps absorbs the rounding of summed frame durations at a window's one-second edge.
const timeEps = 1e-9

// Kind names what a failing Window found.
type Kind string

// Kinds of failure.
const (
	// KindFlash is more than three general flashes in one second over too large an area.
	KindFlash Kind = "flash"
	// KindRedFlash is more than three red flashes in one second over too large an area.
	KindRedFlash Kind = "red_flash"
	// KindPattern is a regular stripe pattern over too large an area.
	KindPattern Kind = "pattern"
)

// Viewing is what the area limit is a share of.
type Viewing string

// Viewing presets.
const (
	// ViewingTV measures against the whole frame, as ITU-R BT.1702 and Ofcom measure against the screen: content viewed at television distance.
	ViewingTV Viewing = "tv"
	// ViewingDesktop measures against the fullest 10 degree field, a 341 x 256 rectangle of a frame shown at 1024 x 768 (WCAG 2.2's note 1, a 15 to 17 inch screen at 22 to 26 inches): a third of the frame's width and height.
	ViewingDesktop Viewing = "desktop"
)

// ParseViewing reads a Viewing preset name, "tv" or "desktop".
func ParseViewing(s string) (Viewing, error) {
	switch v := Viewing(s); v {
	case ViewingTV, ViewingDesktop:
		return v, nil
	}
	return "", fmt.Errorf("flash: unknown viewing %q; want tv or desktop", s)
}

// RedDefinition selects the red flash test.
type RedDefinition string

// Red flash definitions.
const (
	// RedWCAG22 is WCAG 2.2's definition: a transition to or from a saturated red that moves more than RedChromaDelta in CIE 1976 u'v'.
	RedWCAG22 RedDefinition = "wcag22"
	// RedWCAG20 is WCAG 2.0's definition: a transition involving a saturated red whose red excess max(0, R-G-B) changes by more than RedExcessDelta.
	RedWCAG20 RedDefinition = "wcag20"
)

// ParseRedDefinition reads a RedDefinition name, "wcag22" or "wcag20".
func ParseRedDefinition(s string) (RedDefinition, error) {
	switch d := RedDefinition(s); d {
	case RedWCAG22, RedWCAG20:
		return d, nil
	}
	return "", fmt.Errorf("flash: unknown red flash definition %q; want wcag22 or wcag20", s)
}

// Motion is how a failing pattern moves.
type Motion string

// Motions of a pattern.
const (
	// MotionStationary stripes stay where they are.
	MotionStationary Motion = "stationary"
	// MotionChanging stripes change direction, oscillate, flash or reverse in contrast, or move too fast to tell which.
	MotionChanging Motion = "changing"
	// MotionDrifting stripes flow smoothly in one direction, which BT.1702 exempts; no failing window has this motion.
	MotionDrifting Motion = "drifting"
)

// Options tune an Analyzer. The zero value analyzes 60 frames a second against 25% of the whole frame with WCAG 2.2's red flash definition.
type Options struct {
	// FrameRate is how many frames a second Add shows; 0 means DefaultFrameRate. AddFor takes each frame's own duration instead.
	FrameRate float64
	// Viewing is what Area is a share of; empty means ViewingTV.
	Viewing Viewing
	// Area is the area limit, a share in (0, 1] of the frame or of the 10 degree field; 0 means DefaultArea.
	Area float64
	// Grid is the most analysis cells along a frame's longer side, from 1 to MaxGrid; 0 means DefaultGrid. Frames are box-averaged onto it in linear light, and patterns are sampled at twice its resolution, so stripes finer than that blend to grey.
	Grid int
	// Red selects the red flash definition; empty means RedWCAG22.
	Red RedDefinition
	// Background is the colour transparent pixels show over; its alpha is ignored, so the zero value is black.
	Background color.NRGBA
	// Loop plays the sequence repeatedly, so flashes across the seam count; reported windows then start within one play and may wrap past the last frame. A looping analyzer keeps every frame's grid until Report.
	Loop bool
	// SkipPatterns leaves out the regular pattern test.
	SkipPatterns bool
	// FrameStats fills Report.FrameStats with a line per frame, for plots.
	FrameStats bool
}

// normalized returns o with its defaults filled in, or an error naming the first invalid field.
func (o Options) normalized() (Options, error) {
	switch {
	case o.FrameRate == 0:
		o.FrameRate = DefaultFrameRate
	case !(o.FrameRate > 0) || math.IsInf(o.FrameRate, 0):
		return o, fmt.Errorf("flash: frame rate must be a positive, finite number of frames a second, got %g", o.FrameRate)
	}
	if o.Viewing == "" {
		o.Viewing = ViewingTV
	} else if _, err := ParseViewing(string(o.Viewing)); err != nil {
		return o, err
	}
	if o.Area == 0 {
		o.Area = DefaultArea
	}
	if !(o.Area > 0 && o.Area <= 1) {
		return o, fmt.Errorf("flash: area must lie in (0, 1], got %g", o.Area)
	}
	if o.Grid == 0 {
		o.Grid = DefaultGrid
	}
	if o.Grid < 1 || o.Grid > MaxGrid {
		return o, fmt.Errorf("flash: grid must lie in 1 to %d cells, got %d", MaxGrid, o.Grid)
	}
	if o.Red == "" {
		o.Red = RedWCAG22
	} else if _, err := ParseRedDefinition(string(o.Red)); err != nil {
		return o, err
	}
	return o, nil
}

// Validate reports the first invalid field of o; zero fields take their defaults and are valid.
func (o Options) Validate() error {
	_, err := o.normalized()
	return err
}

// Window is a failing run: for flashes, consecutive failing one-second windows from the start of the first to the end of the last; for patterns, consecutive failing frames.
type Window struct {
	Kind Kind `json:"kind"`
	// FirstFrame and LastFrame are the 0-based frames the run covers, inclusive; a looping run that wraps past the last frame ends at or below FirstFrame, and End - Start gives its length.
	FirstFrame int `json:"firstFrame"`
	LastFrame  int `json:"lastFrame"`
	// Start and End are the run's start and end in seconds from the first frame.
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	// Flashes is the most flashes any cell made in one of the run's seconds, half its transitions; patterns have none.
	Flashes float64 `json:"flashes,omitempty"`
	// Area is the largest share of the frame, or of the fullest 10 degree field, the run's flashing cells or patterns covered.
	Area float64 `json:"area"`
	// Pairs is a pattern's most light-dark stripe pairs.
	Pairs int `json:"pairs,omitempty"`
	// Motion is MotionChanging when any frame of a pattern run changes, else MotionStationary.
	Motion Motion `json:"motion,omitempty"`
	// Viewing is what Area is a share of, so Description names it.
	Viewing Viewing `json:"viewing"`
}

// String formats w for logs and CLI diagnostics, such as "flash (frames 0-59): 5 flashes in one second across 100% of the frame".
func (w Window) String() string {
	if w.FirstFrame == w.LastFrame {
		return fmt.Sprintf("%s (frame %d): %s", w.Kind, w.FirstFrame, w.Description())
	}
	return fmt.Sprintf("%s (frames %d-%d): %s", w.Kind, w.FirstFrame, w.LastFrame, w.Description())
}

// Description says what failed, without the kind and frames String adds.
func (w Window) Description() string {
	where := "of the frame"
	if w.Viewing == ViewingDesktop {
		where = "of a 10-degree field"
	}
	pct := strconv.FormatFloat(math.Round(w.Area*1000)/10, 'f', -1, 64)
	flashes := strconv.FormatFloat(w.Flashes, 'f', -1, 64)
	switch w.Kind {
	case KindFlash:
		return fmt.Sprintf("%s flashes in one second across %s%% %s", flashes, pct, where)
	case KindRedFlash:
		return fmt.Sprintf("%s saturated-red flashes in one second across %s%% %s", flashes, pct, where)
	case KindPattern:
		return fmt.Sprintf("%d light-dark stripe pairs, %s, across %s%% %s", w.Pairs, w.Motion, pct, where)
	}
	return fmt.Sprintf("across %s%% %s", pct, where)
}

// Summary is one flash test's worst second.
type Summary struct {
	Pass bool `json:"pass"`
	// MaxFlashes is the most flashes any cell made in any second, and MaxArea the largest share flashing more than three times in a second.
	MaxFlashes float64 `json:"maxFlashes"`
	MaxArea    float64 `json:"maxArea"`
}

// PatternSummary is the pattern test's worst frame.
type PatternSummary struct {
	Pass bool `json:"pass"`
	// MaxArea is the largest share inside patterns that do not drift, and MaxPairs the most light-dark pairs of any pattern.
	MaxArea  float64 `json:"maxArea"`
	MaxPairs int     `json:"maxPairs"`
	// DriftFrames counts the frames with a pattern flowing smoothly in one direction, which is exempt.
	DriftFrames int `json:"driftFrames"`
}

// FrameStat is one frame's line for a plot.
type FrameStat struct {
	// Luminance is the frame's mean relative luminance, and Color its mean colour in 8-bit sRGB.
	Luminance float64
	Color     [3]uint8
	// FlashArea and RedFlashArea are the flashing shares of the one-second window starting at the frame; FlashFail and RedFlashFail say a failing run covers the frame.
	FlashArea, RedFlashArea float64
	FlashFail, RedFlashFail bool
	// PatternArea is the frame's share inside patterns that do not drift, and PatternFail says it is over the limit.
	PatternArea float64
	PatternFail bool
}

// Report is what an Analyzer found.
type Report struct {
	Frames int `json:"frames"`
	// Duration is one play's length in seconds.
	Duration float64 `json:"duration"`
	// Width and Height are the frames' size in pixels, GridWidth and GridHeight the analysis grid's in cells, and FieldWidth and FieldHeight the cells one area measurement covers: the whole grid under ViewingTV, a third of it each way under ViewingDesktop.
	Width       int `json:"width"`
	Height      int `json:"height"`
	GridWidth   int `json:"gridWidth"`
	GridHeight  int `json:"gridHeight"`
	FieldWidth  int `json:"fieldWidth"`
	FieldHeight int `json:"fieldHeight"`
	// Viewing, AreaLimit, Red and Loop are the options the analysis ran with, defaults filled in.
	Viewing   Viewing       `json:"viewing"`
	AreaLimit float64       `json:"areaLimit"`
	Red       RedDefinition `json:"red"`
	Loop      bool          `json:"loop"`
	// Flash and RedFlash summarize the general and red flash tests.
	Flash    Summary `json:"flash"`
	RedFlash Summary `json:"redFlash"`
	// Pattern summarizes the pattern test; nil when it is skipped.
	Pattern *PatternSummary `json:"pattern,omitempty"`
	// Windows are every failing run: general flashes first, then red flashes and patterns, each kind in time order.
	Windows []Window `json:"windows"`
	// FrameStats holds a line per frame when Options.FrameStats is set.
	FrameStats []FrameStat `json:"-"`
}

// OK reports whether no window failed.
func (r Report) OK() bool { return len(r.Windows) == 0 }

// geometry maps a frame's pixels onto the analysis grid and the pattern samples.
type geometry struct {
	w, h   int
	gw, gh int
	// cellX and cellY map each pixel column and row to its grid column and row, and cellPix counts each cell's pixels.
	cellX, cellY []int
	cellPix      []float64
	// patK is the side of the box of pixels a pattern sample averages, patW x patH the samples, and patPix each sample's pixels; patK is 0 when patterns are skipped.
	patK, patW, patH int
	patPix           []float32
	meter            *areaMeter
}

// Analyzer analyzes frames as they are added, keeping only the last second of flash events and the last frame's pattern, so long recordings need not stay in memory. It is not safe for concurrent use.
type Analyzer struct {
	opts    Options
	frames  int
	elapsed float64
	geo     *geometry
	sum     []float64
	row     []uint8
	eng     *engine
	// stored and durs keep every frame's grid and duration for a looping analysis.
	stored [][]uint16
	durs   []float64
	pat    *patternTracker
	stats  []FrameStat
}

// New returns an Analyzer for opts, or an error naming the first invalid option.
func New(opts Options) (*Analyzer, error) {
	o, err := opts.normalized()
	if err != nil {
		return nil, err
	}
	return &Analyzer{opts: o}, nil
}

// Options returns the options a runs with, defaults filled in.
func (a *Analyzer) Options() Options { return a.opts }

// Frames returns the number of frames added.
func (a *Analyzer) Frames() int { return a.frames }

// Add analyzes img as the next frame, shown for 1/FrameRate seconds.
func (a *Analyzer) Add(img image.Image) error { return a.AddFor(img, 1/a.opts.FrameRate) }

// AddFor analyzes img as the next frame, shown for seconds. Every frame must have the first frame's size; a frame that cannot be analyzed returns an error and is not added.
func (a *Analyzer) AddFor(img image.Image, seconds float64) error {
	if img == nil {
		return fmt.Errorf("flash: frame %d is nil", a.frames)
	}
	b := img.Bounds()
	if b.Empty() {
		return fmt.Errorf("flash: frame %d is empty", a.frames)
	}
	if !(seconds > 0) || math.IsInf(seconds, 0) {
		return fmt.Errorf("flash: frame %d shows for %g s; it must show for a positive, finite time", a.frames, seconds)
	}
	if a.geo == nil {
		a.setup(b.Dx(), b.Dy())
	} else if b.Dx() != a.geo.w || b.Dy() != a.geo.h {
		return fmt.Errorf("flash: frame %d is %dx%d, the first frame is %dx%d", a.frames, b.Dx(), b.Dy(), a.geo.w, a.geo.h)
	}
	cells, lum := a.sample(img, b)
	if a.opts.FrameStats {
		a.stats = append(a.stats, frameStat(cells))
	}
	if a.opts.Loop {
		a.stored = append(a.stored, cells)
		a.durs = append(a.durs, seconds)
	} else {
		a.eng.feed(cells, seconds)
	}
	if a.pat != nil {
		a.pat.add(a.frames, a.elapsed, seconds, lum)
	}
	a.frames++
	a.elapsed += seconds
	return nil
}

// Analyze runs an Analyzer over frames, each shown for 1/FrameRate seconds.
func Analyze(frames []image.Image, opts Options) (Report, error) {
	a, err := New(opts)
	if err != nil {
		return Report{}, err
	}
	for _, f := range frames {
		if err := a.Add(f); err != nil {
			return Report{}, err
		}
	}
	return a.Report(), nil
}

// setup sizes the grid and the pattern samples for w x h frames.
func (a *Analyzer) setup(w, h int) {
	g := &geometry{w: w, h: h, gw: w, gh: h}
	if edge := max(w, h); edge > a.opts.Grid {
		s := float64(a.opts.Grid) / float64(edge)
		g.gw = max(1, int(math.Round(float64(w)*s)))
		g.gh = max(1, int(math.Round(float64(h)*s)))
	}
	g.cellX, g.cellY = make([]int, w), make([]int, h)
	g.cellPix = make([]float64, g.gw*g.gh)
	for x := range w {
		g.cellX[x] = x * g.gw / w
	}
	for y := range h {
		g.cellY[y] = y * g.gh / h
	}
	if !a.opts.SkipPatterns {
		edge := 2 * a.opts.Grid
		g.patK = (max(w, h) + edge - 1) / edge
		g.patW, g.patH = (w+g.patK-1)/g.patK, (h+g.patK-1)/g.patK
		g.patPix = make([]float32, g.patW*g.patH)
	}
	for y := range h {
		for x := range w {
			g.cellPix[g.cellY[y]*g.gw+g.cellX[x]]++
			if g.patK > 0 {
				g.patPix[(y/g.patK)*g.patW+x/g.patK]++
			}
		}
	}
	g.meter = newAreaMeter(g.gw, g.gh, a.opts.Viewing)
	a.geo = g
	a.sum = make([]float64, 3*g.gw*g.gh)
	a.row = make([]uint8, 3*w)
	if !a.opts.Loop {
		a.eng = newEngine(g.gw*g.gh, a.opts, g.meter, 0, -1)
	}
	if g.patK > 0 {
		a.pat = newPatternTracker(g, a.opts)
	}
}

// srgbLUT linearizes each 8-bit sRGB value with a11y.SRGBToLinear.
var srgbLUT = func() (t [256]float64) {
	for i := range t {
		t[i] = a11y.SRGBToLinear(float64(i) / 255)
	}
	return t
}()

// sample box-averages img onto the grid, as linear R, G and B scaled to 0..65535 per cell, and onto the pattern samples as relative luminance (nil when patterns are skipped).
func (a *Analyzer) sample(img image.Image, b image.Rectangle) ([]uint16, []float32) {
	g := a.geo
	sum := a.sum
	clear(sum)
	var lum []float32
	if g.patK > 0 {
		lum = make([]float32, g.patW*g.patH)
	}
	bg := [3]uint32{uint32(a.opts.Background.R), uint32(a.opts.Background.G), uint32(a.opts.Background.B)}
	for y := range g.h {
		compositeRow(img, b, y, bg, a.row)
		base := g.cellY[y] * g.gw
		pbase := 0
		if lum != nil {
			pbase = (y / g.patK) * g.patW
		}
		for x := range g.w {
			lr, lg, lb := srgbLUT[a.row[3*x]], srgbLUT[a.row[3*x+1]], srgbLUT[a.row[3*x+2]]
			c := 3 * (base + g.cellX[x])
			sum[c] += lr
			sum[c+1] += lg
			sum[c+2] += lb
			if lum != nil {
				lum[pbase+x/g.patK] += float32(0.2126*lr + 0.7152*lg + 0.0722*lb)
			}
		}
	}
	cells := make([]uint16, len(sum))
	for i, s := range sum {
		cells[i] = uint16(math.Round(min(max(s/g.cellPix[i/3], 0), 1) * 65535))
	}
	for i := range lum {
		lum[i] /= g.patPix[i]
	}
	return cells, lum
}

// compositeRow writes row y of img, composited over bg as a display shows it, as 8-bit sRGB R, G and B into dst.
func compositeRow(img image.Image, b image.Rectangle, y int, bg [3]uint32, dst []uint8) {
	w := len(dst) / 3
	switch m := img.(type) {
	case *image.NRGBA:
		p := m.Pix[m.PixOffset(b.Min.X, b.Min.Y+y):]
		for x := range w {
			al := uint32(p[4*x+3])
			for k := range 3 {
				v := uint32(p[4*x+k])
				if al < 255 {
					v = (al*v + (255-al)*bg[k] + 127) / 255
				}
				dst[3*x+k] = uint8(v)
			}
		}
	case *image.RGBA:
		p := m.Pix[m.PixOffset(b.Min.X, b.Min.Y+y):]
		for x := range w {
			al := uint32(p[4*x+3])
			for k := range 3 {
				v := uint32(p[4*x+k])
				if al < 255 {
					v += ((255-al)*bg[k] + 127) / 255
				}
				dst[3*x+k] = uint8(min(v, 255))
			}
		}
	default:
		for x := range w {
			c := color.NRGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
			al := uint32(c.A)
			for k, v := range [3]uint32{uint32(c.R), uint32(c.G), uint32(c.B)} {
				if al < 255 {
					v = (al*v + (255-al)*bg[k] + 127) / 255
				}
				dst[3*x+k] = uint8(v)
			}
		}
	}
}

// frameStat returns a frame's mean luminance and colour from its cells.
func frameStat(cells []uint16) FrameStat {
	var sum [3]float64
	n := len(cells) / 3
	for p := range n {
		for c := range 3 {
			sum[c] += float64(cells[3*p+c]) / 65535
		}
	}
	var st FrameStat
	for c := range 3 {
		sum[c] /= float64(n)
		st.Color[c] = linearToSRGB8(sum[c])
	}
	st.Luminance = 0.2126*sum[0] + 0.7152*sum[1] + 0.0722*sum[2]
	return st
}

// linearToSRGB8 encodes a linear value as an 8-bit sRGB value.
func linearToSRGB8(c float64) uint8 {
	c = min(max(c, 0), 1)
	u := 12.92 * c
	if c > 0.0031308 {
		u = 1.055*math.Pow(c, 1/2.4) - 0.055
	}
	return uint8(math.Round(u * 255))
}

// Report returns what the frames added so far show, as if the sequence ended after the last one. It may be called at any time and does not change the analyzer.
func (a *Analyzer) Report() Report {
	r := Report{Frames: a.frames, Duration: a.elapsed, Viewing: a.opts.Viewing, AreaLimit: a.opts.Area, Red: a.opts.Red, Loop: a.opts.Loop, Windows: []Window{}}
	r.Flash.Pass, r.RedFlash.Pass = true, true
	if !a.opts.SkipPatterns {
		r.Pattern = &PatternSummary{Pass: true}
	}
	if a.frames == 0 {
		return r
	}
	g := a.geo
	r.Width, r.Height, r.GridWidth, r.GridHeight = g.w, g.h, g.gw, g.gh
	r.FieldWidth, r.FieldHeight = g.meter.fw, g.meter.fh

	n := a.frames
	var eng *engine
	offset := 0.0
	if a.opts.Loop {
		// one play to settle, one play of window starts and enough more plays for their windows to end in
		cycles := 2 + int(math.Ceil(1/a.elapsed-timeEps))
		eng = newEngine(g.gw*g.gh, a.opts, g.meter, n, 2*n)
		for i := range n * cycles {
			if i == n {
				offset = eng.t
			}
			eng.feed(a.stored[i%n], a.durs[i%n])
		}
	} else {
		eng = a.eng.snapshot()
	}
	eng.finish()

	var stats []FrameStat
	if a.opts.FrameStats {
		stats = slices.Clone(a.stats)
	}
	for k, kind := range [2]Kind{KindFlash, KindRedFlash} {
		sum := eng.sum[k]
		sum.Pass = len(eng.out[k]) == 0
		if k == 0 {
			r.Flash = sum
		} else {
			r.RedFlash = sum
		}
		for _, w := range eng.out[k] {
			w.Kind, w.Viewing = kind, a.opts.Viewing
			// a looping run may cover every frame of a play, and more, before its frames are folded into one play
			everyFrame := w.LastFrame-w.FirstFrame+1 >= n
			if a.opts.Loop {
				w.FirstFrame, w.LastFrame = w.FirstFrame%n, w.LastFrame%n
				w.Start, w.End = w.Start-offset, w.End-offset
			}
			r.Windows = append(r.Windows, w)
			if stats != nil {
				for i := w.FirstFrame; ; i = (i + 1) % n {
					if k == 0 {
						stats[i].FlashFail = true
					} else {
						stats[i].RedFlashFail = true
					}
					if i == w.LastFrame && !everyFrame || (i+1)%n == w.FirstFrame {
						break
					}
				}
			}
		}
		if stats != nil {
			for i, area := range eng.areas[k] {
				if k == 0 {
					stats[i].FlashArea = area
				} else {
					stats[i].RedFlashArea = area
				}
			}
		}
	}
	if a.pat != nil {
		sum, windows, areas := a.pat.report(n, a.elapsed)
		r.Pattern = &sum
		r.Windows = append(r.Windows, windows...)
		if stats != nil {
			for i, area := range areas {
				stats[i].PatternArea = area
				stats[i].PatternFail = area > a.opts.Area
			}
		}
	}
	r.FrameStats = stats
	return r
}
