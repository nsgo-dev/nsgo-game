package softraster_test

import (
	"image"
	"image/color"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/shaderref"
	"github.com/nsgo-dev/nsgo-game/pkg/softraster"
	"github.com/nsgo-dev/nsgo/core"
)

var (
	red   = color.RGBA{255, 0, 0, 255}
	green = color.RGBA{0, 255, 0, 255}
	white = color.RGBA{255, 255, 255, 255}
)

// growGreen is a CPU reference that paints every texel of src green and adds a one-texel red border outside src's bounds, as an outline does.
func growGreen(src image.Image) *image.RGBA {
	b := src.Bounds()
	out := image.NewRGBA(b.Inset(-1))
	for y := out.Rect.Min.Y; y < out.Rect.Max.Y; y++ {
		for x := out.Rect.Min.X; x < out.Rect.Max.X; x++ {
			if image.Pt(x, y).In(b) {
				out.SetRGBA(x, y, green)
			} else {
				out.SetRGBA(x, y, red)
			}
		}
	}
	return out
}

// shadedPaint returns a paint registered with ref, or skips the test in a build without the shader compiler.
func shadedPaint(t *testing.T, ref shaderref.Func) core.ShaderPaint {
	t.Helper()
	prog, err := core.CompileShader("package main\n\nfunc Fragment(dst vec4, pos vec2) vec4 {\n\treturn vec4(0, 1, 0, 1)\n}\n")
	if err != nil {
		t.Skipf("no shader compiler: %v", err)
	}
	if !shaderref.Enabled() {
		t.Fatal("linking softraster did not enable shaderref")
	}
	p := prog.Paint(nil)
	if ref != nil {
		shaderref.Register(p, ref)
	}
	return p
}

// whiteImage is a w by h opaque white image whose bounds start at (5, 7), so the tests catch a sampler that forgets the origin.
func whiteImage(w, h int) core.ImageSource {
	px := image.NewRGBA(image.Rect(5, 7, 5+w, 7+h))
	for i := range px.Pix {
		px.Pix[i] = 0xff
	}
	return core.ImageSource{Pixels: px}
}

func TestRenderOpsShadesImagesWithACPUReference(t *testing.T) {
	paint := shadedPaint(t, growGreen)
	src := whiteImage(2, 2)
	d := core.NewDrawing(nil)
	d.SetShader(paint)
	// The source rectangle reaches one texel past the image on every side, where only the shaded image has texels.
	d.DrawImageFrom(src, -1, -1, 4, 4, 1, 1, 4, 4)
	d.DrawAtlas(src, []core.AtlasSprite{{Rect: core.Bounds{Size: core.Size{Width: 2, Height: 2}}, Transform: core.AtlasTransform{A: 1, D: 1, TX: 6, TY: 2}}})
	d.DrawVertices(src, []core.CanvasVertex{
		{Position: core.Point{X: 0, Y: 6}},
		{Position: core.Point{X: 2, Y: 6}, TexCoord: core.Point{X: 2}},
		{Position: core.Point{X: 0, Y: 8}, TexCoord: core.Point{Y: 2}},
	})
	d.ClearShader()
	d.DrawImageIn(src, 8, 6, 2, 2)
	img, rep := softraster.RenderOpsReport(10, 8, d, softraster.Options{})
	if len(rep.Unshaded) != 0 {
		t.Errorf("Unshaded = %v, want none", rep.Unshaded)
	}
	for _, c := range []struct {
		name string
		x, y int
		want color.RGBA
	}{
		{"image border", 1, 1, red},
		{"image border", 4, 4, red},
		{"image", 2, 2, green},
		{"image", 3, 3, green},
		{"atlas", 6, 2, green},
		{"atlas", 7, 3, green},
		{"vertices", 0, 6, green},
		{"after ClearShader", 8, 6, white},
	} {
		if got := img.RGBAAt(c.x, c.y); got != c.want {
			t.Errorf("%s pixel (%d, %d) = %v, want %v", c.name, c.x, c.y, got, c.want)
		}
	}
}

func TestRenderOpsReportsShadedOpsWithoutACPUReference(t *testing.T) {
	paint := shadedPaint(t, nil)
	src := whiteImage(2, 2)
	inner := core.NewDrawing(nil)
	inner.SetShader(paint).DrawImageIn(src, 0, 0, 2, 2)
	off := &core.OffscreenCanvas{Size: core.Size{Width: 2, Height: 2}, Drawing: inner}
	d := core.NewDrawing(nil)
	d.DrawImageIn(core.ImageSource{Offscreen: off}, 0, 0, 2, 2)
	d.DrawShader(paint, 2, 0, 2, 2)
	img, rep := softraster.RenderOpsReport(4, 2, d, softraster.Options{})
	if got := img.RGBAAt(0, 0); got != white {
		t.Errorf("shaded image in an offscreen drawing = %v, want it unshaded (%v)", got, white)
	}
	if got := img.RGBAAt(2, 0); got != (color.RGBA{}) {
		t.Errorf("DrawShader pixel = %v, want nothing drawn", got)
	}
	if rep.Unshaded["DrawImage"] != 1 || rep.Unshaded["DrawShader"] != 1 || len(rep.Unshaded) != 2 {
		t.Errorf("Unshaded = %v, want DrawImage and DrawShader once each", rep.Unshaded)
	}
	if plain := softraster.RenderOps(4, 2, d, softraster.Options{}); plain.RGBAAt(0, 0) != white {
		t.Errorf("RenderOps differs from RenderOpsReport")
	}
}
