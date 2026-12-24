package flash

import (
	"encoding/json"
	"image"
	"image/color"
	"math"
	"reflect"
	"strings"
	"testing"
)

var (
	black = color.NRGBA{0, 0, 0, 255}
	white = color.NRGBA{255, 255, 255, 255}
	red   = color.NRGBA{255, 0, 0, 255}
	full  = image.Rect(0, 0, 64, 36)
)

// grey returns the 8-bit grey whose relative luminance is closest to l.
func grey(l float64) color.NRGBA {
	v := linearToSRGB8(l)
	return color.NRGBA{v, v, v, 255}
}

// square returns frame i of a hz square wave at fps: whether it shows the second state.
func square(i int, hz, fps float64) bool {
	return int(math.Floor(float64(i)*2*hz/fps))%2 == 1
}

// flashFrame is a w x h frame of base with the rect region in c.
func flashFrame(w, h int, base, c color.NRGBA, region image.Rectangle) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			if image.Pt(x, y).In(region) {
				img.SetNRGBA(x, y, c)
			} else {
				img.SetNRGBA(x, y, base)
			}
		}
	}
	return img
}

// strobe is seconds of a hz flash between a and b over region of a 64x36 frame at 30 fps, the rest of the frame a.
func strobe(hz, seconds float64, a, b color.NRGBA, region image.Rectangle) []image.Image {
	const fps = 30.0
	frames := make([]image.Image, int(seconds*fps))
	for i := range frames {
		c := a
		if square(i, hz, fps) {
			c = b
		}
		frames[i] = flashFrame(64, 36, a, c, region)
	}
	return frames
}

// analyse runs frames at 30 fps unless o says otherwise.
func analyse(t *testing.T, frames []image.Image, o Options) Report {
	t.Helper()
	if o.FrameRate == 0 {
		o.FrameRate = 30
	}
	r, err := Analyze(frames, o)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func kinds(r Report) map[Kind]int {
	m := map[Kind]int{}
	for _, w := range r.Windows {
		m[w.Kind]++
	}
	return m
}

func TestAFiveHertzFullFrameFlashFails(t *testing.T) {
	r := analyse(t, strobe(5, 2, black, white, full), Options{})
	if r.OK() || r.Flash.Pass {
		t.Fatalf("a 5 Hz black and white strobe passed: %+v", r)
	}
	if r.Flash.MaxFlashes != 5 || r.Flash.MaxArea != 1 {
		t.Errorf("general: %+v, want 5 flashes over the whole frame", r.Flash)
	}
	if !r.RedFlash.Pass || kinds(r)[KindRedFlash] != 0 {
		t.Errorf("black and white failed the red test: %+v", r.Windows)
	}
	w := r.Windows[0]
	if w.Kind != KindFlash || w.FirstFrame != 0 || w.Start != 0 || w.Flashes != 5 || w.Area != 1 {
		t.Errorf("first window %+v", w)
	}
	if !(w.End > w.Start+1-1e-3) || w.LastFrame <= w.FirstFrame {
		t.Errorf("window %+v ends before a second has passed", w)
	}
	if got := w.String(); got != "flash (frames 0-59): 5 flashes in one second across 100% of the frame" {
		t.Errorf("String() = %q", got)
	}
}

func TestATwoHertzFlashPasses(t *testing.T) {
	r := analyse(t, strobe(2, 3, black, white, full), Options{})
	if !r.OK() {
		t.Fatalf("a 2 Hz strobe failed: %+v", r.Windows)
	}
	if r.Flash.MaxFlashes != 2 {
		t.Errorf("max flashes %g, want 2", r.Flash.MaxFlashes)
	}
}

func TestThreeFlashesASecondPassAndFourFail(t *testing.T) {
	if r := analyse(t, strobe(3, 3, black, white, full), Options{}); !r.OK() {
		t.Errorf("3 Hz failed with %g flashes", r.Flash.MaxFlashes)
	}
	if r := analyse(t, strobe(4, 3, black, white, full), Options{}); r.OK() {
		t.Errorf("4 Hz passed with %g flashes", r.Flash.MaxFlashes)
	}
}

func TestAFadeIsOneChange(t *testing.T) {
	// black to white over ten frames and back, twice a second at 60 fps: two flashes a second
	frames := make([]image.Image, 120)
	for i := range frames {
		step := i % 30
		if step > 15 {
			step = 30 - step
		}
		v := uint8(min(255, step*255/10))
		frames[i] = flashFrame(8, 8, color.NRGBA{v, v, v, 255}, black, image.Rectangle{})
	}
	if r := analyse(t, frames, Options{FrameRate: 60}); !r.OK() || r.Flash.MaxFlashes != 2 {
		t.Errorf("fade: %+v %+v", r.Flash, r.Windows)
	}
}

func TestTheAreaOfAFlashDecides(t *testing.T) {
	tenth := image.Rect(0, 0, 6, 36)  // 9.4% of the frame
	forty := image.Rect(0, 0, 26, 36) // 40.6%
	r := analyse(t, strobe(5, 2, black, white, tenth), Options{})
	if !r.OK() {
		t.Errorf("a 5 Hz flash over 10%% of the frame failed: %+v", r.Windows)
	}
	if !(math.Abs(r.Flash.MaxArea-6.0/64) <= 1e-9) {
		t.Errorf("max area %g, want %g", r.Flash.MaxArea, 6.0/64)
	}
	if r := analyse(t, strobe(5, 2, black, white, forty), Options{}); r.OK() || !(math.Abs(r.Windows[0].Area-26.0/64) <= 1e-9) {
		t.Errorf("a 5 Hz flash over 40%% of the frame: %+v", r.Windows)
	}
	// a larger area limit lets it pass
	if r := analyse(t, strobe(5, 2, black, white, forty), Options{Area: 0.5}); !r.OK() {
		t.Errorf("40%% failed a 50%% limit: %+v", r.Windows)
	}
	// on a desktop the tenth fills more than a quarter of a 10 degree field, a third of the frame across
	r = analyse(t, strobe(5, 2, black, white, tenth), Options{Viewing: ViewingDesktop})
	if r.OK() || r.Viewing != ViewingDesktop {
		t.Errorf("a tenth of the frame passed the desktop field: %+v", r)
	}
	if want := 6.0 / 21; !(math.Abs(r.Flash.MaxArea-want) <= 1e-9) {
		t.Errorf("desktop area %g, want %g of a 21x12 field", r.Flash.MaxArea, want)
	}
	if !strings.HasSuffix(r.Windows[0].String(), "of a 10-degree field") {
		t.Errorf("desktop window %q does not name the field", r.Windows[0])
	}
	// a window read back from JSON still names the field it measured
	data, err := json.Marshal(r.Windows[0])
	if err != nil {
		t.Fatal(err)
	}
	var back Window
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if back != r.Windows[0] || back.String() != r.Windows[0].String() {
		t.Errorf("JSON round trip of %q gave %q (%s)", r.Windows[0], back, data)
	}
}

func TestViewingPresetsGiveTheDocumentedAreaLimits(t *testing.T) {
	frame := []image.Image{flashFrame(1024, 768, black, black, image.Rectangle{})}
	for _, c := range []struct {
		viewing Viewing
		fw, fh  int
	}{
		// ITU-R BT.1702: a quarter of the whole screen
		{ViewingTV, 1024, 768},
		// WCAG 2.2: a quarter of any 10 degree field, 341 x 256 of a 1024 x 768 screen
		{ViewingDesktop, 341, 256},
	} {
		r := analyse(t, frame, Options{Viewing: c.viewing, Grid: 1024, SkipPatterns: true})
		if r.Viewing != c.viewing || r.AreaLimit != DefaultArea || r.GridWidth != 1024 || r.GridHeight != 768 || r.FieldWidth != c.fw || r.FieldHeight != c.fh {
			t.Errorf("%s: area limit %g of a %dx%d field on a %dx%d grid, want %g of %dx%d", c.viewing, r.AreaLimit, r.FieldWidth, r.FieldHeight, r.GridWidth, r.GridHeight, DefaultArea, c.fw, c.fh)
		}
	}
	// the default grid keeps the field a third of the frame each way
	if r := analyse(t, frame, Options{Viewing: ViewingDesktop, SkipPatterns: true}); r.GridWidth != 160 || r.GridHeight != 120 || r.FieldWidth != 53 || r.FieldHeight != 40 {
		t.Errorf("default grid %dx%d, field %dx%d", r.GridWidth, r.GridHeight, r.FieldWidth, r.FieldHeight)
	}
}

func TestTheDarkerStateMustBeBelowPointEight(t *testing.T) {
	// both states bright: a change of 0.15 whose darker state is not below 0.80 is no flash
	if r := analyse(t, strobe(5, 2, grey(0.85), white, full), Options{}); !r.OK() {
		t.Errorf("0.85 to 1.0 failed: %+v", r.Flash)
	}
	// the same change among dark states is
	if r := analyse(t, strobe(5, 2, black, grey(0.15), full), Options{}); r.OK() {
		t.Errorf("0 to 0.15 passed: %+v", r.Flash)
	}
	// a change under 10% of the maximum is not
	if r := analyse(t, strobe(5, 2, black, grey(0.05), full), Options{}); !r.OK() || r.Flash.MaxFlashes != 0 {
		t.Errorf("0 to 0.05 counted: %+v", r.Flash)
	}
	// a darker state just below 0.80 counts
	if r := analyse(t, strobe(5, 2, grey(0.78), white, full), Options{}); r.OK() {
		t.Errorf("0.78 to 1.0 passed: %+v", r.Flash)
	}
}

func TestAConstantLuminanceRedFlashFailsWCAG22(t *testing.T) {
	same := grey(0.2126) // the luminance of pure red
	r := analyse(t, strobe(5, 2, same, red, full), Options{})
	if k := kinds(r); k[KindRedFlash] == 0 || k[KindFlash] != 0 || r.RedFlash.Pass || !r.Flash.Pass || r.Red != RedWCAG22 {
		t.Errorf("red against equal grey: %+v", r.Windows)
	}
	if r.RedFlash.MaxFlashes != 5 || r.RedFlash.MaxArea != 1 {
		t.Errorf("red summary %+v", r.RedFlash)
	}
	// the same luminance change in grey is the general test's alone
	r = analyse(t, strobe(5, 2, black, same, full), Options{})
	if k := kinds(r); k[KindFlash] == 0 || k[KindRedFlash] != 0 {
		t.Errorf("grey against black: %+v", r.Windows)
	}
	// red against black fails both
	r = analyse(t, strobe(5, 2, black, red, full), Options{})
	if k := kinds(r); k[KindFlash] == 0 || k[KindRedFlash] == 0 {
		t.Errorf("red against black: %+v", r.Windows)
	}
	// a dim red too dark for a general flash is still a red one
	r = analyse(t, strobe(5, 2, black, color.NRGBA{96, 0, 0, 255}, full), Options{})
	if k := kinds(r); k[KindRedFlash] == 0 || k[KindFlash] != 0 {
		t.Errorf("dim red against black: %+v", r.Windows)
	}
	// an orange below the 0.8 red ratio is no red flash
	r = analyse(t, strobe(5, 2, same, color.NRGBA{255, 140, 0, 255}, full), Options{})
	if kinds(r)[KindRedFlash] != 0 {
		t.Errorf("orange counted as saturated red: %+v", r.Windows)
	}
}

func TestRedDefinitionsDiffer(t *testing.T) {
	// two reds of one chromaticity, 0.09 apart in luminance: WCAG 2.0's red excess changes, WCAG 2.2's chromaticity does not
	dim := color.NRGBA{200, 0, 0, 255}
	frames := strobe(5, 2, red, dim, full)
	if r := analyse(t, frames, Options{}); !r.OK() {
		t.Errorf("WCAG 2.2 counted a change of red brightness alone: %+v", r.Windows)
	}
	r := analyse(t, frames, Options{Red: RedWCAG20})
	if k := kinds(r); k[KindRedFlash] == 0 || k[KindFlash] != 0 || r.Red != RedWCAG20 {
		t.Errorf("WCAG 2.0 red excess: %+v", r.Windows)
	}
	// both count red against the grey of its luminance, and neither counts it at 2 Hz
	same := grey(0.2126)
	for _, d := range []RedDefinition{RedWCAG22, RedWCAG20} {
		if r := analyse(t, strobe(5, 2, same, red, full), Options{Red: d}); r.RedFlash.Pass {
			t.Errorf("%s passed a 5 Hz red strobe", d)
		}
		if r := analyse(t, strobe(2, 2, same, red, full), Options{Red: d}); !r.OK() {
			t.Errorf("%s failed a 2 Hz red strobe: %+v", d, r.Windows)
		}
	}
}

func TestStateOfFollowsTheDefinitions(t *testing.T) {
	w := stateOf(65535, 65535, 65535)
	if !(math.Abs(w.lum-1) <= 1e-9) || w.redSat || !(math.Abs(w.u-d65[0]) <= 1e-3) || !(math.Abs(w.v-d65[1]) <= 1e-3) {
		t.Errorf("white: %+v", w)
	}
	r := stateOf(65535, 0, 0)
	if !r.redSat || !(math.Abs(r.lum-0.2126) <= 1e-9) || !(math.Abs(r.u-0.4507) <= 1e-3) || !(math.Abs(r.v-0.5229) <= 1e-3) || r.excess != 1 {
		t.Errorf("red: %+v", r)
	}
	if b := stateOf(0, 0, 0); b.redSat || b.u != d65[0] || b.v != d65[1] {
		t.Errorf("black: %+v", b)
	}
	if !(math.Abs(srgbLUT[128]-0.2158605) <= 1e-6) {
		t.Errorf("sRGB 128 linearizes to %g", srgbLUT[128])
	}
}

func TestEveryFailingWindowIsReported(t *testing.T) {
	// two seconds of strobe, two still, two more of strobe: two runs, each with its frames
	frames := strobe(5, 2, black, white, full)
	frames = append(frames, strobe(0, 2, black, black, full)...)
	frames = append(frames, strobe(5, 2, black, white, full)...)
	r := analyse(t, frames, Options{})
	var runs []Window
	for _, w := range r.Windows {
		if w.Kind == KindFlash {
			runs = append(runs, w)
		}
	}
	if len(runs) != 2 {
		t.Fatalf("flash windows %+v, want two", r.Windows)
	}
	if runs[0].FirstFrame != 0 || runs[0].LastFrame < 59 || runs[0].LastFrame >= 120 {
		t.Errorf("first run %+v", runs[0])
	}
	if runs[1].FirstFrame <= runs[0].LastFrame || runs[1].FirstFrame >= 150 || runs[1].LastFrame != 179 || !(math.Abs(runs[1].End-6) <= 1e-9) {
		t.Errorf("second run %+v", runs[1])
	}
}

func TestReportDoesNotChangeTheAnalyzer(t *testing.T) {
	frames := strobe(5, 3, black, white, full)
	frames[50] = flashFrame(64, 36, black, white, image.Rect(0, 0, 64, 2)) // a pattern-free odd frame
	a, err := New(Options{FrameRate: 30, FrameStats: true})
	if err != nil {
		t.Fatal(err)
	}
	for i, f := range frames {
		if err := a.Add(f); err != nil {
			t.Fatal(err)
		}
		if i != 44 && i != len(frames)-1 {
			continue
		}
		got := a.Report()
		if again := a.Report(); !reflect.DeepEqual(got, again) {
			t.Fatalf("after %d frames two reports differ:\n%+v\n%+v", i+1, got, again)
		}
		if want := analyse(t, frames[:i+1], Options{FrameStats: true}); !reflect.DeepEqual(got, want) {
			t.Fatalf("after %d frames the streamed report differs from one analysis:\n%+v\n%+v", i+1, got, want)
		}
	}
}

func TestLoopingCountsAcrossTheSeam(t *testing.T) {
	// two frames, black then white, at 10 fps: one transition a play, five flashes a second looped
	a, err := New(Options{Loop: true})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := New(Options{})
	for _, c := range []color.NRGBA{black, white} {
		f := flashFrame(8, 8, c, c, image.Rectangle{})
		if err := a.AddFor(f, 0.1); err != nil {
			t.Fatal(err)
		}
		if err := b.AddFor(f, 0.1); err != nil {
			t.Fatal(err)
		}
	}
	if r := b.Report(); !r.OK() {
		t.Errorf("one play failed: %+v", r.Windows)
	}
	r := a.Report()
	if r.OK() || r.Flash.MaxFlashes != 5 || !r.Loop {
		t.Fatalf("looped: %+v", r)
	}
	// the windows starting at either frame fail; the second's ends at frame 0 five plays on
	if w := r.Windows[0]; w.FirstFrame != 0 || w.Start != 0 || w.LastFrame != 0 || !(math.Abs(w.End-1.1) <= 1e-9) {
		t.Errorf("looped window %+v, want frame 0 at 0 s to frame 0 at 1.1 s", w)
	}
}

func TestLoopingFrameStatsMarkEveryFrameOfARunCoveringThePlay(t *testing.T) {
	// two frames at 10 fps, looped: the failing run covers both frames and ends back at frame 0
	a, err := New(Options{Loop: true, FrameStats: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []color.NRGBA{black, white} {
		if err := a.AddFor(flashFrame(8, 8, c, c, image.Rectangle{}), 0.1); err != nil {
			t.Fatal(err)
		}
	}
	r := a.Report()
	if r.OK() || len(r.FrameStats) != 2 {
		t.Fatalf("looped: %+v", r)
	}
	for i, st := range r.FrameStats {
		if !st.FlashFail {
			t.Errorf("frame %d not marked failing: %+v", i, st)
		}
	}
}

func TestTransparentPixelsShowTheBackground(t *testing.T) {
	clear := color.NRGBA{}
	frames := strobe(5, 2, black, clear, full)
	if r := analyse(t, frames, Options{}); !r.OK() {
		t.Errorf("clear over black flashed: %+v", r.Windows)
	}
	if r := analyse(t, frames, Options{Background: white}); r.OK() {
		t.Error("clear over white against black passed")
	}
	// premultiplied RGBA frames composite the same way
	rgba := make([]image.Image, len(frames))
	for i, f := range frames {
		img := image.NewRGBA(f.Bounds())
		for y := range 36 {
			for x := range 64 {
				img.Set(x, y, f.At(x, y))
			}
		}
		rgba[i] = img
	}
	if r := analyse(t, rgba, Options{Background: white}); r.OK() {
		t.Error("clear RGBA over white against black passed")
	}
}

func TestTheGridAveragesFineDetail(t *testing.T) {
	// a checkerboard of single pixels inverting at 5 Hz averages to an even grey on a coarser grid
	board := func(inv bool) *image.NRGBA {
		img := image.NewNRGBA(image.Rect(0, 0, 320, 180))
		for y := range 180 {
			for x := range 320 {
				c := black
				if ((x+y)%2 == 0) != inv {
					c = white
				}
				img.SetNRGBA(x, y, c)
			}
		}
		return img
	}
	frames := make([]image.Image, 60)
	for i := range frames {
		frames[i] = board(square(i, 5, 30))
	}
	r := analyse(t, frames, Options{SkipPatterns: true})
	if !r.OK() || r.GridWidth != 160 || r.GridHeight != 90 {
		t.Errorf("default grid: %dx%d %+v", r.GridWidth, r.GridHeight, r.Windows)
	}
	if r := analyse(t, frames, Options{Grid: 320, SkipPatterns: true}); r.OK() || r.GridWidth != 320 {
		t.Errorf("full-resolution grid: %dx%d %+v", r.GridWidth, r.GridHeight, r.Windows)
	}
}

func TestFrameStats(t *testing.T) {
	r := analyse(t, strobe(5, 2, black, white, image.Rect(0, 0, 32, 36)), Options{FrameStats: true})
	if len(r.FrameStats) != 60 {
		t.Fatalf("%d frame stats, want 60", len(r.FrameStats))
	}
	if st := r.FrameStats[0]; !st.FlashFail || st.FlashArea != 0.5 || st.Color != [3]uint8{0, 0, 0} || st.Luminance != 0 {
		t.Errorf("frame 0: %+v", st)
	}
	if st := r.FrameStats[3]; !(math.Abs(st.Luminance-0.5) <= 1e-4) || st.Color[0] != linearToSRGB8(0.5) {
		t.Errorf("frame 3: %+v", st)
	}
	if r := analyse(t, strobe(5, 1, black, white, full), Options{}); r.FrameStats != nil {
		t.Errorf("frame stats kept without the option: %d", len(r.FrameStats))
	}
}

func TestOptionErrors(t *testing.T) {
	for _, o := range []Options{
		{FrameRate: -1},
		{FrameRate: math.NaN()},
		{FrameRate: math.Inf(1)},
		{Area: -0.1},
		{Area: 1.5},
		{Area: math.NaN()},
		{Viewing: "phone"},
		{Grid: -1},
		{Grid: MaxGrid + 1},
		{Red: "wcag21"},
	} {
		if err := o.Validate(); err == nil {
			t.Errorf("%+v validated", o)
		}
		if _, err := New(o); err == nil {
			t.Errorf("New(%+v) succeeded", o)
		}
	}
	a, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	if o := a.Options(); o.FrameRate != DefaultFrameRate || o.Area != DefaultArea || o.Grid != DefaultGrid || o.Viewing != ViewingTV || o.Red != RedWCAG22 {
		t.Errorf("defaults %+v", o)
	}
	if v, err := ParseViewing("desktop"); err != nil || v != ViewingDesktop {
		t.Errorf("ParseViewing(desktop) = %q, %v", v, err)
	}
	if d, err := ParseRedDefinition("wcag20"); err != nil || d != RedWCAG20 {
		t.Errorf("ParseRedDefinition(wcag20) = %q, %v", d, err)
	}
}

func TestFramesThatCannotBeAnalyzed(t *testing.T) {
	a, _ := New(Options{})
	for _, c := range []struct {
		img     image.Image
		seconds float64
		want    string
	}{
		{nil, 0.1, "nil"},
		{image.NewNRGBA(image.Rectangle{}), 0.1, "empty"},
		{image.NewNRGBA(image.Rect(0, 0, 4, 4)), 0, "positive"},
		{image.NewNRGBA(image.Rect(0, 0, 4, 4)), math.Inf(1), "positive"},
	} {
		if err := a.AddFor(c.img, c.seconds); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("AddFor(%v, %g) = %v, want an error saying %q", c.img, c.seconds, err, c.want)
		}
	}
	if err := a.Add(image.NewNRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	if err := a.Add(image.NewNRGBA(image.Rect(0, 0, 5, 4))); err == nil || !strings.Contains(err.Error(), "first frame is 4x4") {
		t.Errorf("a frame of another size: %v", err)
	}
	if a.Frames() != 1 {
		t.Errorf("Frames() = %d, want 1", a.Frames())
	}
	if _, err := Analyze([]image.Image{nil}, Options{}); err == nil {
		t.Error("Analyze accepted a nil frame")
	}
	if r := (&Analyzer{opts: Options{Viewing: ViewingTV}}).Report(); !r.OK() || !r.Flash.Pass || r.Pattern == nil || r.Frames != 0 {
		t.Errorf("empty report %+v", r)
	}
}

func TestOtherImageTypes(t *testing.T) {
	// a paletted strobe reads like its NRGBA equivalent
	pal := color.Palette{color.Black, color.White}
	frames := make([]image.Image, 60)
	for i := range frames {
		img := image.NewPaletted(image.Rect(0, 0, 16, 16), pal)
		if square(i, 5, 30) {
			for j := range img.Pix {
				img.Pix[j] = 1
			}
		}
		frames[i] = img
	}
	if r := analyse(t, frames, Options{}); r.Flash.Pass || r.Flash.MaxFlashes != 5 {
		t.Errorf("paletted strobe: %+v", r.Flash)
	}
}
