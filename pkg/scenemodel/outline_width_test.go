package scenemodel_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func TestMaterialFromFileOutlineWidthSource(t *testing.T) {
	rm, err := resource.ParseAs[*resource.Material]([]byte("type: material\nversion: 1\noutline:\n  width: 2\n  widthVertexChannel: a\n  widthMap:\n    texture: w.png\n    channel: g\n"))
	if err != nil {
		t.Fatalf("ParseAs: %v", err)
	}
	src := scenemodel.MaterialFromFile(rm).OutlineWidthSource
	if src.VertexChannel != scenemodel.ColorChannelA || src.TextureChannel != scenemodel.ColorChannelG {
		t.Fatalf("OutlineWidthSource = %+v, want vertex channel a and texture channel g", src)
	}
	plain, err := resource.ParseAs[*resource.Material]([]byte("type: material\nversion: 1\noutline:\n  width: 2\n"))
	if err != nil {
		t.Fatalf("ParseAs plain: %v", err)
	}
	if src := scenemodel.MaterialFromFile(plain).OutlineWidthSource; src != (scenemodel.OutlineWidthSource{}) {
		t.Fatalf("OutlineWidthSource without width sources = %+v, want zero", src)
	}
}

// solidPNG encodes a 4x4 image filled with c.
func solidPNG(t *testing.T, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

// outlineWidthBoxImage renders a box seen face on, its vertex colors red 1 and green 0.4 everywhere and alpha 1 on its -X half and 0 on its +X half, with the outline block outline laid over the model's material, and the same box without an outline.
func outlineWidthBoxImage(t *testing.T, skinned bool, outline string) (outlined, plain *image.RGBA) {
	t.Helper()
	spec := vcBoxSpec(t, func(p math3d.Vec3) math3d.Vec4 {
		if p.X < 0 {
			return math3d.Vec4{X: 1, Y: 0.4, Z: 1, W: 1}
		}
		return math3d.Vec4{X: 1, Y: 0.4, Z: 1, W: 0}
	})
	spec.skinned = skinned
	render := func(mat string) *image.RGBA {
		fsys := fstest.MapFS{
			"models/box.gltf":              {Data: buildVCGLTF(t, spec)},
			"materials/ink.material.yaml":  {Data: []byte("type: material\nversion: 1\nbaseColor: '#e8c070'\n" + mat)},
			"textures/width_green.png":     {Data: solidPNG(t, color.NRGBA{G: 255, A: 255})},
			"textures/width_half_gray.png": {Data: solidPNG(t, color.NRGBA{R: 188, G: 188, B: 188, A: 255})},
		}
		doc, err := sceneformat.Parse(fmt.Appendf(nil, `version: %d
name: OutlineWidth
environment:
  sky:
    kind: color
    color: '#d8e0ec'
layers:
  - name: level
    objects:
      - id: cam
        posZ: 3
        camera:
          fov: 45
          current: true
      - id: box
        rotX: 0.3
        model: models/box.gltf
        material: materials/ink.material.yaml
`, sceneformat.CurrentVersion))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		img, err := scenemodel.RenderImage(doc, scenemodel.NewAssets(fsys), scenemodel.RenderImageOptions{Width: 160, Height: 120, Shading: scenemodel.ShadingUnlit})
		if err != nil {
			t.Fatalf("RenderImage: %v", err)
		}
		return img
	}
	return render(outline), render("")
}

// outlineSides counts the outline pixels left and right of the image's center column on the rows through the box's middle.
func outlineSides(outlined, plain *image.RGBA) (left, right int) {
	b := outlined.Bounds()
	for y := b.Dy()/2 - 8; y <= b.Dy()/2+8; y++ {
		for x := range b.Dx() {
			gc := outlined.RGBAAt(x, y)
			if gc == plain.RGBAAt(x, y) || !isDarkOutlinePixel(gc) {
				continue
			}
			if x < b.Dx()/2 {
				left++
			} else {
				right++
			}
		}
	}
	return left, right
}

// TestOutlineWidthVertexChannelThinsToNothing checks that a vertex color channel scales the outline width per vertex, in screen and world space, on static and skinned meshes, and that a width of 0 draws no outline at all (#3947).
func TestOutlineWidthVertexChannelThinsToNothing(t *testing.T) {
	for _, space := range []struct{ name, width string }{{"screen", "6"}, {"world", "0.08"}} {
		for _, skinned := range []bool{false, true} {
			name := fmt.Sprintf("%s/skinned=%v", space.name, skinned)
			t.Run(name, func(t *testing.T) {
				base := fmt.Sprintf("outline:\n  color: '#101018'\n  width: %s\n  space: %s\n", space.width, space.name)
				full, plain := outlineWidthBoxImage(t, skinned, base)
				fl, fr := outlineSides(full, plain)
				if fl < 20 || fr < 20 {
					t.Fatalf("uniform outline pixels = (left %d, right %d), want both >= 20", fl, fr)
				}
				faded, plain := outlineWidthBoxImage(t, skinned, base+"  widthVertexChannel: a\n")
				l, r := outlineSides(faded, plain)
				if l < 20 {
					t.Errorf("weighted outline pixels on the alpha-1 side = %d, want >= 20", l)
				}
				if r != 0 {
					t.Errorf("weighted outline pixels on the alpha-0 side = %d, want 0", r)
				}
				// The red channel is 1 everywhere, so weighting by it draws the uniform outline.
				red, plain := outlineWidthBoxImage(t, skinned, base+"  widthVertexChannel: r\n")
				if rl, rr := outlineSides(red, plain); rl != fl || rr != fr {
					t.Errorf("red-weighted outline pixels = (%d, %d), want the uniform (%d, %d)", rl, rr, fl, fr)
				}
				thin, plain := outlineWidthBoxImage(t, skinned, base+"  widthVertexChannel: g\n")
				if gl, gr := outlineSides(thin, plain); gl == 0 || gr == 0 || gl >= fl || gr >= fr {
					t.Errorf("green-weighted (0.4) outline pixels = (%d, %d), want some on each side, fewer than the uniform (%d, %d)", gl, gr, fl, fr)
				}
			})
		}
	}
}

// TestOutlineWidthMapChannel checks that a width map's chosen channel scales the outline width: a channel at 0 draws none, one at 1 the full width and one at half the width a thinner line (#3947).
func TestOutlineWidthMapChannel(t *testing.T) {
	base := "outline:\n  color: '#101018'\n  width: 6\n"
	full, plain := outlineWidthBoxImage(t, false, base)
	fl, fr := outlineSides(full, plain)
	if fl < 20 || fr < 20 {
		t.Fatalf("uniform outline pixels = (%d, %d), want both >= 20", fl, fr)
	}
	green, plain := outlineWidthBoxImage(t, false, base+"  widthMap:\n    texture: textures/width_green.png\n    channel: g\n")
	if gl, gr := outlineSides(green, plain); gl != fl || gr != fr {
		t.Errorf("green-channel outline pixels = (%d, %d), want the uniform (%d, %d)", gl, gr, fl, fr)
	}
	red, plain := outlineWidthBoxImage(t, false, base+"  widthMap:\n    texture: textures/width_green.png\n")
	if rl, rr := outlineSides(red, plain); rl != 0 || rr != 0 {
		t.Errorf("red-channel outline pixels = (%d, %d), want none", rl, rr)
	}
	half, plain := outlineWidthBoxImage(t, false, base+"  widthMap:\n    texture: textures/width_half_gray.png\n")
	if hl, hr := outlineSides(half, plain); hl == 0 || hr == 0 || hl+hr >= fl+fr {
		t.Errorf("half-width outline pixels = (%d, %d), want some on each side and fewer than the uniform (%d, %d)", hl, hr, fl, fr)
	}
}
