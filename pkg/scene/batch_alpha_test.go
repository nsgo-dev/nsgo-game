package scene_test

import (
	"image"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// TestDepthSortedLayerKeepsBatchAlpha checks that a layer sorted by Y, which draws its batches' sprites through a scratch batch of its own, still applies each batch's Alpha, and keeps batches with different Alpha apart (#4760).
func TestDepthSortedLayerKeepsBatchAlpha(t *testing.T) {
	px := image.NewRGBA(image.Rect(0, 0, 1, 1))
	copy(px.Pix, []byte{0xff, 0xff, 0xff, 0xff})
	f := sprite.Frame{Name: "f", W: 1, H: 1, Width: 1, Height: 1}
	atlas := &sprite.Atlas{Image: core.ImageSource{Pixels: px}, Frames: map[string]sprite.Frame{"f": f}}
	newBatch := func(alpha float32, xs ...float32) *sprite.Batch {
		b := &sprite.Batch{Atlas: atlas, Alpha: alpha}
		for _, x := range xs {
			s := sprite.NewSprite(f)
			s.X = x
			b.Sprites = append(b.Sprites, &s)
		}
		return b
	}
	l := scene.NewLayer("sorted", scene.SpaceScreen, 0)
	l.DepthSort = scene.SortY
	l.AddBatch(newBatch(0.5, 0, 1))
	l.AddBatch(newBatch(1, 2))
	l.AddBatch(newBatch(-1, 3))
	sc := scene.NewScene(nil)
	sc.AddLayer(l)
	d := core.NewDrawing(nil)
	sc.Draw(d)
	img := gametest.RenderOps(4, 1, d)
	want := []uint8{128, 128, 255, 0}
	for x, w := range want {
		if got := img.RGBAAt(x, 0).A; got != w {
			t.Errorf("pixel %d alpha = %d, want %d", x, got, w)
		}
	}
}
