package scenemodel

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// TestUnpackAheadServesAnyOrder takes the pictures in and against the order they are decoded in: every picture arrives, no more than unpackWorkers are held, and nothing waits forever.
func TestUnpackAheadServesAnyOrder(t *testing.T) {
	var textures []*Texture
	for i := range 12 {
		img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
		for p := range 16 {
			img.SetNRGBA(p%4, p/4, color.NRGBA{R: uint8(i), A: 255})
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		packed, err := render3d.NewEncodedImage(buf.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		textures = append(textures, &Texture{Image: packed})
	}
	backwards := slices.Clone(textures)
	slices.Reverse(backwards)
	for name, order := range map[string][]*Texture{"in order": textures, "backwards": backwards, "only some": textures[5:7]} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				u := newUnpackAhead(textures)
				ahead := 0
				for _, tex := range order {
					synctest.Wait()
					if n := len(u.slots); n > unpackWorkers {
						t.Fatalf("%d pictures are held decoded, want at most %d", n, unpackWorkers)
					}
					buf, ok, err := u.take(tex)
					if err != nil {
						t.Fatal(err)
					}
					if !ok {
						continue // the renderer decodes this one itself
					}
					ahead++
					if want := slices.Index(textures, tex); int(buf.Pixels[0]) != want {
						t.Errorf("picture %d came for %d", buf.Pixels[0], want)
					}
				}
				if name == "in order" && ahead != len(textures) {
					t.Errorf("%d of %d pictures were ready", ahead, len(textures))
				}
				u.stop()
			})
		})
	}
}
