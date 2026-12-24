package scene_test

import (
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

var backdropAtlas = &sprite.Atlas{
	Image: core.ImageSource{URI: "asset:backdrop.png"},
	Frames: map[string]sprite.Frame{
		"band": {Name: "band", W: 100, H: 20, Width: 100, Height: 20},
	},
}

// firstGap returns the first coordinate in [lo, hi] that no drawn image covers along the x axis (y when vertical is set), or ok when the images cover the whole span.
func firstGap(draws []gametest.ImageDraw, lo, hi float32, vertical bool) (gap float32, ok bool) {
	type span struct{ lo, hi float32 }
	spans := make([]span, 0, len(draws))
	for _, im := range draws {
		s := span{lo: float32(math.Inf(1)), hi: float32(math.Inf(-1))}
		for _, c := range im.Corners {
			v := float32(c.X)
			if vertical {
				v = float32(c.Y)
			}
			s.lo, s.hi = min(s.lo, v), max(s.hi, v)
		}
		spans = append(spans, s)
	}
	slices.SortFunc(spans, func(a, b span) int {
		switch {
		case a.lo < b.lo:
			return -1
		case a.lo > b.lo:
			return 1
		}
		return 0
	})
	const eps = 1e-3
	at := lo
	for _, s := range spans {
		if s.lo > at+eps {
			break
		}
		at = max(at, s.hi)
	}
	if at+eps < hi {
		return at, false
	}
	return 0, true
}

// centredBandScene returns a 100x50 view over one repeating layer holding a 100x20 band whose origin is its centre, placed at the layer origin, so its content spans [-50, 50] x [-10, 10].
func centredBandScene(repeatX, repeatY bool) (*scene.Scene, *scene.Layer, *sprite.Sprite) {
	band := sprite.NewSprite(backdropAtlas.Frames["band"])
	band.OriginX, band.OriginY = 50, 10
	layer := scene.NewParallaxLayer("backdrop", 0, 1, 1)
	layer.RepeatX, layer.RepeatWidth = repeatX, 100
	layer.RepeatY, layer.RepeatHeight = repeatY, 20
	layer.AddBatch(&sprite.Batch{Atlas: backdropAtlas, Sprites: []*sprite.Sprite{&band}})
	sc := scene.NewScene(&tilemap.Camera{Zoom: 1, Width: 100, Height: 50})
	sc.AddLayer(layer)
	return sc, layer, &band
}

func TestRepeatXCoversViewWhenContentIsCentredOnOrigin(t *testing.T) {
	sc, _, _ := centredBandScene(true, false)
	for camX := float32(-230); camX <= 230; camX += 7 {
		sc.Camera.X = camX
		d := &core.Drawing{}
		sc.Draw(d)
		if gap, ok := firstGap(gametest.ImageDraws(d), 0, 100, false); !ok {
			t.Fatalf("camera x %v: view column at x=%v is empty", camX, gap)
		}
	}
}

func TestRepeatYCoversViewWhenContentIsCentredOnOrigin(t *testing.T) {
	sc, _, _ := centredBandScene(false, true)
	for camY := float32(-95); camY <= 95; camY += 3 {
		sc.Camera.Y = camY
		d := &core.Drawing{}
		sc.Draw(d)
		if gap, ok := firstGap(gametest.ImageDraws(d), 0, 50, true); !ok {
			t.Fatalf("camera y %v: view row at y=%v is empty", camY, gap)
		}
	}
}

func TestRepeatRangesMatchViewCellsWhenContentLiesInsideCell(t *testing.T) {
	cloud := sprite.NewSprite(testAtlas.Frames["hero"])
	cloud.X, cloud.Y = 20, 30
	withSprite := scene.NewParallaxLayer("clouds", 0, 1, 1)
	withSprite.AddBatch(&sprite.Batch{Atlas: testAtlas, Sprites: []*sprite.Sprite{&cloud}})
	withDrawable := scene.NewParallaxLayer("stars", 0, 1, 1)
	withDrawable.AddDrawable(scene.NewDrawable(func(d *core.Drawing) { d.FillRect(-500, -500, 4, 4) }))
	for _, l := range []*scene.Layer{withSprite, withDrawable, scene.NewParallaxLayer("empty", 0, 1, 1)} {
		l.RepeatX, l.RepeatWidth = true, 100
		l.RepeatY, l.RepeatHeight = true, 60
		for _, view := range []core.Bounds{
			{Origin: core.Point{X: 30, Y: 0}, Size: core.Size{Width: 200, Height: 100}},
			{Origin: core.Point{X: -50, Y: -50}, Size: core.Size{Width: 100, Height: 100}},
			{Origin: core.Point{X: -250.5, Y: 17.25}, Size: core.Size{Width: 33, Height: 7}},
			{Origin: core.Point{X: 100, Y: 60}, Size: core.Size{Width: 100, Height: 60}},
		} {
			minCol, maxCol, minRow, maxRow, rx, ry := l.RepeatRanges(view)
			x0, x1 := float64(view.Origin.X), float64(view.Origin.X+view.Size.Width)
			y0, y1 := float64(view.Origin.Y), float64(view.Origin.Y+view.Size.Height)
			want := [4]int{int(math.Floor(x0 / 100)), int(math.Ceil(x1/100)) - 1, int(math.Floor(y0 / 60)), int(math.Ceil(y1/60)) - 1}
			if got := [4]int{minCol, maxCol, minRow, maxRow}; !rx || !ry || got != want {
				t.Fatalf("%s view %+v: RepeatRanges = %v (rx=%v ry=%v), want %v", l.Name, view, got, rx, ry, want)
			}
		}
	}
}

func TestRepeatRangesBoundWideContent(t *testing.T) {
	wide := sprite.NewSprite(backdropAtlas.Frames["band"])
	wide.ScaleX = 1e6
	layer := scene.NewParallaxLayer("wide", 0, 1, 1)
	layer.RepeatX, layer.RepeatWidth = true, 1
	layer.AddBatch(&sprite.Batch{Atlas: backdropAtlas, Sprites: []*sprite.Sprite{&wide}})
	minCol, maxCol, _, _, rx, _ := layer.RepeatRanges(core.Bounds{Size: core.Size{Width: 10, Height: 10}})
	if !rx || minCol < -128 || maxCol > 9+128 || minCol > 0 || maxCol < 9 {
		t.Fatalf("RepeatRanges over 1e8-wide content = [%d, %d] (rx=%v), want the view's cells [0, 9] widened by at most 128 per side", minCol, maxCol, rx)
	}
}

func TestHitTestFindsRepeatCopyOfCentredContent(t *testing.T) {
	sc, layer, band := centredBandScene(true, false)
	sc.Camera.X = 30 // view x [-20, 80]; layer x 70 lies in copy 1, which spans [50, 150]
	hit, ok := sc.HitTest(core.Point{X: 90, Y: 25})
	if !ok || hit.Sprite != band || hit.Layer != layer {
		t.Fatalf("HitTest at the view's right edge = %+v, %v; want the band", hit, ok)
	}
	if !(math.Abs(float64(hit.Point.X+30)) <= 1e-3) {
		t.Fatalf("hit.Point.X = %v, want -30 in copy 1", hit.Point.X)
	}
	// Layer x 560 lies beyond the view in copy 6, which spans [550, 650].
	hit, ok = sc.HitTest(core.Point{X: 580, Y: 25})
	if !ok || hit.Sprite != band || !(math.Abs(float64(hit.Point.X+40)) <= 1e-3) {
		t.Fatalf("HitTest beyond the view = %+v, %v; want the band at local x -40", hit, ok)
	}
}

func TestRepeatRangesMeasureContentInsideGroups(t *testing.T) {
	_, direct, _ := centredBandScene(true, true)
	band := sprite.NewSprite(backdropAtlas.Frames["band"])
	band.OriginX, band.OriginY = 50, 10
	canvas := scene.NewCanvasGroup(nil)
	canvas.Items = []scene.Item{{Batch: &sprite.Batch{Atlas: backdropAtlas, Sprites: []*sprite.Sprite{&band}}}}
	cached := scene.NewCachedGroup(nil, nil)
	cached.Bounds = core.Bounds{Origin: core.Point{X: -50, Y: -10}, Size: core.Size{Width: 100, Height: 20}}
	var layers []*scene.Layer
	for _, add := range []func(*scene.Layer){
		func(l *scene.Layer) { l.AddCanvasGroup(canvas) },
		func(l *scene.Layer) { l.AddCachedGroup(cached) },
	} {
		l := scene.NewParallaxLayer("grouped", 0, 1, 1)
		l.RepeatX, l.RepeatWidth = true, 100
		l.RepeatY, l.RepeatHeight = true, 20
		add(l)
		layers = append(layers, l)
	}
	for _, view := range []core.Bounds{
		{Origin: core.Point{X: -20, Y: -25}, Size: core.Size{Width: 100, Height: 50}},
		{Origin: core.Point{X: 145, Y: 33}, Size: core.Size{Width: 100, Height: 50}},
	} {
		minCol, maxCol, minRow, maxRow, _, _ := direct.RepeatRanges(view)
		want := [4]int{minCol, maxCol, minRow, maxRow}
		for i, l := range layers {
			minCol, maxCol, minRow, maxRow, _, _ := l.RepeatRanges(view)
			if got := [4]int{minCol, maxCol, minRow, maxRow}; got != want {
				t.Fatalf("group %d view %+v: RepeatRanges = %v, want %v as for the band added directly", i, view, got, want)
			}
		}
	}
}
