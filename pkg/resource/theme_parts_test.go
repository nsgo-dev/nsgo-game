package resource_test

import (
	"image"
	"image/color"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo/core"
)

const partsTheme = `# yaml-language-server: $schema=https://nsgo.games/schemas/resource.v1.json
type: theme
version: 1
name: kit
styleBoxes:
  check:
    kind: image
    image: ui/check.png
  fill:
    kind: image
    image: ui/fill.png
  frame:
    kind: image
    image: ui/frame.png
  knob:
    kind: image
    image: ui/knob.png
  thumb:
    kind: image
    image: ui/thumb.png
  thumb_pressed:
    kind: image
    image: ui/thumb_pressed.png
  track:
    kind: image
    image: ui/track.png
types:
  progress_bar:
    normal:
      box: track
    parts:
      fill:
        normal: fill
  scrollbar:
    parts:
      thumb:
        normal: thumb
        pressed: thumb_pressed
      track:
        normal: track
  slider:
    normal:
      box: frame
    parts:
      fill:
        normal: fill
      thumb:
        normal: thumb
        hover: thumb_pressed
      track:
        normal: track
  toggle:
    parts:
      check:
        normal: check
      knob:
        normal: knob
      track:
        normal: track
variations:
  gold_slider:
    base: slider
    parts:
      thumb:
        normal: knob
`

var partColors = map[string]color.RGBA{
	"ui/check.png":         {R: 0x20, G: 0xb0, B: 0x40, A: 255},
	"ui/fill.png":          {R: 0xd0, G: 0x80, B: 0x20, A: 255},
	"ui/frame.png":         {R: 0x18, G: 0x20, B: 0x30, A: 255},
	"ui/knob.png":          {R: 0xf0, G: 0xe0, B: 0x90, A: 255},
	"ui/thumb.png":         {R: 0x90, G: 0x40, B: 0xc0, A: 255},
	"ui/thumb_pressed.png": {R: 0xc0, G: 0x70, B: 0xf0, A: 255},
	"ui/track.png":         {R: 0x40, G: 0x30, B: 0x28, A: 255},
}

// partImages loads every image in partColors as a solid 6x6 nine-slice.
func partImages(path string) (gameui.NineSlice, bool) {
	c, ok := partColors[path]
	if !ok {
		return gameui.NineSlice{}, false
	}
	img := image.NewRGBA(image.Rect(0, 0, 6, 6))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	return gameui.NineSlice{Image: core.ImageSource{Pixels: img}, Src: core.Bounds{Size: core.Size{Width: 6, Height: 6}}, Left: 2, Top: 2, Right: 2, Bottom: 2}, true
}

func renderPartsRoot(t *testing.T, th *gameui.Theme, w gameui.Widget, width, height int, prepare func(*gameui.Root)) *image.RGBA {
	t.Helper()
	root := gameui.NewRoot(w)
	root.Theme = th
	if prepare != nil {
		prepare(root)
	}
	d := &core.Drawing{}
	root.Draw(d, core.Bounds{Size: core.Size{Width: core.Points(width), Height: core.Points(height)}})
	return gametest.RenderOps(width, height, d, gametest.RenderOptions{Background: color.RGBA{A: 255}})
}

func wantPartPixel(t *testing.T, img *image.RGBA, x, y int, path, what string) {
	t.Helper()
	if got, want := img.RGBAAt(x, y), partColors[path]; got != want {
		t.Errorf("%s at (%d, %d) = %v, want %s's %v", what, x, y, got, path, want)
	}
}

func TestThemePartsRoundTripUnchanged(t *testing.T) {
	th, err := resource.ParseAs[*resource.Theme]([]byte(partsTheme))
	if err != nil {
		t.Fatal(err)
	}
	out, err := resource.Encode(th)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != partsTheme {
		t.Fatalf("Encode(Parse(file)) changed the file:\n%s", out)
	}
	clone := resource.Clone(th)
	clone.Types["slider"].Parts["thumb"] = resource.ThemePartStyle{Normal: "knob"}
	if th.Types["slider"].Parts["thumb"].Normal != "thumb" {
		t.Fatalf("Clone shares the parts map with the original")
	}
}

func TestThemePartsDrawFromImages(t *testing.T) {
	doc, err := resource.ParseAs[*resource.Theme]([]byte(partsTheme))
	if err != nil {
		t.Fatal(err)
	}
	th := doc.ApplyWithImages(gameui.DefaultTheme(), partImages)

	sl := &gameui.Slider{Min: 0, Max: 1, Value: 0.25, Width: 200, Height: 40}
	img := renderPartsRoot(t, &th, sl, 200, 40, nil)
	tr := sl.TrackBounds()
	tx, tw := float32(tr.Origin.X), float32(tr.Size.Width)
	wantPartPixel(t, img, 2, 2, "ui/frame.png", "slider frame")
	wantPartPixel(t, img, int(tx+tw*0.9), 20, "ui/track.png", "slider track")
	wantPartPixel(t, img, int(tx+tw*0.05), 20, "ui/fill.png", "slider fill")
	wantPartPixel(t, img, int(tx+tw*0.25), 10, "ui/thumb.png", "slider thumb at the value")
	img = renderPartsRoot(t, &th, sl, 200, 40, func(r *gameui.Root) { r.OnPointerMove(core.Point{X: 100, Y: 20}) })
	wantPartPixel(t, img, int(tx+tw*0.25), 10, "ui/thumb_pressed.png", "hovered slider thumb")
	sl.Value, sl.Variation = 0.75, "gold_slider"
	img = renderPartsRoot(t, &th, sl, 200, 40, nil)
	wantPartPixel(t, img, int(tx+tw*0.75), 10, "ui/knob.png", "variation thumb following the value")
	wantPartPixel(t, img, int(tx+tw*0.5), 20, "ui/fill.png", "variation inherits the fill")

	tog := &gameui.Toggle{Checked: true, Width: 160, Height: 40}
	img = renderPartsRoot(t, &th, tog, 160, 40, nil)
	wantPartPixel(t, img, 15, 20, "ui/check.png", "checked checkbox")
	tog.Checked = false
	img = renderPartsRoot(t, &th, tog, 160, 40, nil)
	wantPartPixel(t, img, 15, 20, "ui/track.png", "unchecked checkbox")
	sw := &gameui.Toggle{Style: gameui.ToggleSwitch, Width: 160, Height: 40}
	img = renderPartsRoot(t, &th, sw, 160, 40, nil)
	wantPartPixel(t, img, 15, 20, "ui/knob.png", "switch knob")
	wantPartPixel(t, img, 35, 20, "ui/track.png", "switch track")

	pb := &gameui.ProgressBar{Value: 0.5, Width: 100, Height: 24}
	img = renderPartsRoot(t, &th, pb, 100, 24, nil)
	wantPartPixel(t, img, 10, 12, "ui/fill.png", "progress fill")
	wantPartPixel(t, img, 90, 12, "ui/track.png", "progress track")

	sc := &gameui.Scroll{Vertical: true, ScrollbarVisible: gameui.ScrollbarAlways, Width: 100, Height: 80, Child: &gameui.VBox{Height: 400}}
	img = renderPartsRoot(t, &th, sc, 100, 80, nil)
	wantPartPixel(t, img, 95, 10, "ui/thumb.png", "scrollbar thumb")
	wantPartPixel(t, img, 95, 60, "ui/track.png", "scrollbar track")
}
