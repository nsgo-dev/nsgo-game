package sceneformat_test

import (
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

var backdropResolver = sceneformat.AtlasMap{
	"backdrop": &sprite.Atlas{
		Image: core.ImageSource{URI: "asset:backdrop.png"},
		Frames: map[string]sprite.Frame{
			"band": {Name: "band", W: 100, H: 20, Width: 100, Height: 20},
		},
	},
}

// drawnSpanGap returns the first coordinate in [lo, hi] that no drawn image covers along the x axis (y when vertical is set), or ok when the images cover the whole span.
func drawnSpanGap(draws []gametest.ImageDraw, lo, hi float32, vertical bool) (gap float32, ok bool) {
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

// centredBandScene builds a 100x50 view over one repeating layer holding a 100x20 band sprite whose origin is its centre, at the layer origin, so its content spans [-50, 50] x [-10, 10].
func centredBandScene(t *testing.T, repeatX, repeatY bool) *sceneformat.BuiltScene {
	t.Helper()
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "Centred Backdrop",
		VirtualWidth:  100,
		VirtualHeight: 50,
		Camera:        &sceneformat.CameraDoc{},
		Layers: []sceneformat.LayerDoc{{
			Name:         "backdrop",
			Space:        sceneformat.SpaceWorld,
			RepeatX:      repeatX,
			RepeatY:      repeatY,
			RepeatWidth:  100,
			RepeatHeight: 20,
			Objects: []sceneformat.ObjectDoc{
				{ID: "band", OriginX: 50, OriginY: 10, Sprite: &sceneformat.SpriteRef{Atlas: "backdrop", Frame: "band"}},
			},
		}},
	}
	built, err := sceneformat.Build(doc, backdropResolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

func TestRepeatXCoversViewWhenContentIsCentredOnOrigin(t *testing.T) {
	built := centredBandScene(t, true, false)
	for camX := float32(-230); camX <= 230; camX += 7 {
		built.Camera.X = camX
		d := &core.Drawing{}
		built.Draw(d)
		if gap, ok := drawnSpanGap(gametest.ImageDraws(d), 0, 100, false); !ok {
			t.Fatalf("camera x %v: view column at x=%v is empty", camX, gap)
		}
	}
}

func TestRepeatYCoversViewWhenContentIsCentredOnOrigin(t *testing.T) {
	built := centredBandScene(t, false, true)
	for camY := float32(-95); camY <= 95; camY += 3 {
		built.Camera.Y = camY
		d := &core.Drawing{}
		built.Draw(d)
		if gap, ok := drawnSpanGap(gametest.ImageDraws(d), 0, 50, true); !ok {
			t.Fatalf("camera y %v: view row at y=%v is empty", camY, gap)
		}
	}
}

func TestRepeatTileRangesMatchViewCellsWhenContentLiesInsideCell(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "Inside Cell",
		VirtualWidth:  200,
		VirtualHeight: 100,
		Layers: []sceneformat.LayerDoc{{
			Name:         "clouds",
			Space:        sceneformat.SpaceWorld,
			RepeatX:      true,
			RepeatY:      true,
			RepeatWidth:  100,
			RepeatHeight: 60,
			Objects: []sceneformat.ObjectDoc{
				{ID: "cloud", X: 20, Y: 30, Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"}},
			},
		}},
	}
	built, err := sceneformat.Build(doc, caveResolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	layer := built.Layer("clouds")
	for _, tc := range []struct{ camX, camY, vw, vh float32 }{
		{130, 50, 200, 100},
		{0, 0, 100, 100},
		{-234, 20.75, 33, 7},
		{150, 90, 100, 60},
	} {
		minCol, maxCol, minRow, maxRow, rx, ry := layer.RepeatTileRanges(tc.camX, tc.camY, tc.vw, tc.vh, 1, 0)
		x0, x1 := float64(tc.camX-tc.vw/2), float64(tc.camX+tc.vw/2)
		y0, y1 := float64(tc.camY-tc.vh/2), float64(tc.camY+tc.vh/2)
		want := [4]int{int(math.Floor(x0 / 100)), int(math.Ceil(x1/100)) - 1, int(math.Floor(y0 / 60)), int(math.Ceil(y1/60)) - 1}
		if got := [4]int{minCol, maxCol, minRow, maxRow}; !rx || !ry || got != want {
			t.Fatalf("camera %+v: RepeatTileRanges = %v (rx=%v ry=%v), want %v", tc, got, rx, ry, want)
		}
	}
}

func TestRepeatTileRangesCoverCentredPolygon(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 3
name: Centred Polygon
virtualWidth: 100
virtualHeight: 50
layers:
  - name: hills
    repeatX: true
    repeatWidth: 100
    objects:
      - id: hill
        components:
          polygon2d:
            color: "#ffffff"
            points: [[-50, -10], [50, -10], [50, 10], [-50, 10]]
            version: 1
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := sceneformat.Build(doc, meshImageResolver{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	// View x [-20, 80]: copy 1 spans [50, 150] and fills the view's right edge.
	minCol, maxCol, _, _, rx, _ := built.Layer("hills").RepeatTileRanges(30, 0, 100, 50, 1, 0)
	if !rx || minCol != -1 || maxCol != 1 {
		t.Fatalf("RepeatTileRanges = [%d, %d] (rx=%v), want [-1, 1]", minCol, maxCol, rx)
	}
}

func TestRepeatTileRangesCoverCentredGraphics(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 3
name: Centred Graphics
virtualWidth: 100
virtualHeight: 50
layers:
  - name: hills
    repeatX: true
    repeatWidth: 100
    objects:
      - id: hill
        graphics2d:
          shapes:
            - kind: rect
              x: -50
              y: -10
              width: 100
              height: 20
              fill: {color: "#ffffff"}
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	// View x [-20, 80]: copy 1 spans [50, 150] and fills the view's right edge.
	minCol, maxCol, _, _, rx, _ := built.Layer("hills").RepeatTileRanges(30, 0, 100, 50, 1, 0)
	if !rx || minCol != -1 || maxCol != 1 {
		t.Fatalf("RepeatTileRanges = [%d, %d] (rx=%v), want [-1, 1]", minCol, maxCol, rx)
	}
}
