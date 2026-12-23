package sprite_test

import (
	"image"
	"image/color"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/shaderref"
	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/softraster"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// whiteAtlas is a w by h atlas of opaque white with one frame "f" covering it.
func whiteAtlas(w, h int) (*sprite.Atlas, sprite.Frame) {
	px := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range px.Pix {
		px.Pix[i] = 0xff
	}
	f := sprite.Frame{Name: "f", W: float32(w), H: float32(h), Width: float32(w), Height: float32(h)}
	return &sprite.Atlas{Image: core.ImageSource{Pixels: px}, Frames: map[string]sprite.Frame{"f": f}}, f
}

// TestRenderOpsShadesColorMatrix is #4759's reproduction: the golden renderer draws a Batch.ColorMatrix as the CPU fallback (-tags nsgo_noshader) draws it, with or without the shader compiler.
func TestRenderOpsShadesColorMatrix(t *testing.T) {
	atlas, f := whiteAtlas(2, 2)
	s := sprite.NewSprite(f)
	m := sprite.Invert()
	b := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&s}, ColorMatrix: &m}
	d := core.NewDrawing(nil)
	b.Draw(d)
	img, rep := softraster.RenderOpsReport(2, 2, d, softraster.Options{})
	if len(rep.Unshaded) != 0 {
		t.Errorf("Unshaded = %v, want none", rep.Unshaded)
	}
	for y := range 2 {
		for x := range 2 {
			if got, want := img.RGBAAt(x, y), (color.RGBA{0, 0, 0, 255}); got != want {
				t.Errorf("RenderOps pixel (%d, %d) = %v, want %v", x, y, got, want)
			}
		}
	}
	if got, want := gametest.RenderOps(2, 2, d).RGBAAt(0, 0), (color.RGBA{0, 0, 0, 255}); got != want {
		t.Errorf("gametest.RenderOps pixel (0, 0) = %v, want %v", got, want)
	}
}

// TestRenderOpsShadesColorMatrixRun checks a run of sprites under one ColorMatrix paint, which Batch draws as one shaded DrawAtlas.
func TestRenderOpsShadesColorMatrixRun(t *testing.T) {
	atlas, f := whiteAtlas(2, 2)
	s1 := sprite.NewSprite(f)
	s2 := sprite.NewSprite(f)
	s2.X = 2
	m := sprite.Grayscale().Mul(sprite.Brightness(-0.5))
	b := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&s1, &s2}, ColorMatrix: &m}
	d := core.NewDrawing(nil)
	b.Draw(d)
	img, rep := softraster.RenderOpsReport(4, 2, d, softraster.Options{})
	if len(rep.Unshaded) != 0 {
		t.Errorf("Unshaded = %v, want none", rep.Unshaded)
	}
	want := color.RGBA{128, 128, 128, 255}
	for x := range 4 {
		if got := img.RGBAAt(x, 1); got != want {
			t.Errorf("pixel (%d, 1) = %v, want %v", x, got, want)
		}
	}
}

// TestRenderOpsShadesEffect checks that the golden renderer draws a GPU-eligible Effect (a silhouette with an outline reaching past the atlas) as -tags nsgo_noshader draws it.
func TestRenderOpsShadesEffect(t *testing.T) {
	atlas, f := whiteAtlas(2, 2)
	s := sprite.NewSprite(f)
	s.X, s.Y = 2, 2
	s.Effect = &sprite.Effect{
		Flash:   sprite.Silhouette(core.RGB(0xff0000)),
		Outline: sprite.Outline{Color: core.RGB(0x0000ff), Thickness: 1},
	}
	b := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&s}}
	d := core.NewDrawing(nil)
	b.Draw(d)
	img, rep := softraster.RenderOpsReport(6, 6, d, softraster.Options{})
	if len(rep.Unshaded) != 0 {
		t.Errorf("Unshaded = %v, want none", rep.Unshaded)
	}
	red, blue := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}
	for _, c := range []struct {
		x, y int
		want color.RGBA
	}{{2, 2, red}, {3, 3, red}, {1, 2, blue}, {4, 3, blue}, {2, 1, blue}, {3, 4, blue}, {0, 0, color.RGBA{}}} {
		if got := img.RGBAAt(c.x, c.y); got != c.want {
			t.Errorf("pixel (%d, %d) = %v, want %v", c.x, c.y, got, c.want)
		}
	}
}

// TestRenderOpsReportsUnknownShader checks that a shaded op with no CPU reference is drawn as a platform without canvas shading draws it and reported.
func TestRenderOpsReportsUnknownShader(t *testing.T) {
	if !hasShaderCompiler {
		t.Skip("needs the shader compiler")
	}
	prog, err := core.CompileShader("package main\n\nfunc Fragment(dst vec4, pos vec2) vec4 {\n\treturn vec4(0, 1, 0, 1)\n}\n")
	if err != nil {
		t.Fatal(err)
	}
	atlas, f := whiteAtlas(2, 2)
	s := sprite.NewSprite(f)
	b := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&s}, Shader: prog.Paint(nil)}
	d := core.NewDrawing(nil)
	b.Draw(d)
	d.DrawShader(prog.Paint(nil), 0, 0, 2, 2)
	img, rep := softraster.RenderOpsReport(2, 2, d, softraster.Options{})
	if got, want := img.RGBAAt(0, 0), (color.RGBA{255, 255, 255, 255}); got != want {
		t.Errorf("pixel (0, 0) = %v, want the unshaded %v", got, want)
	}
	if rep.Unshaded["DrawImage"] != 1 || rep.Unshaded["DrawShader"] != 1 || len(rep.Unshaded) != 2 {
		t.Errorf("Unshaded = %v, want DrawImage and DrawShader once each", rep.Unshaded)
	}
}

// TestRenderOpsShadesCachedColorMatrixAfterManyPaints checks that a Batch's cached ColorMatrix paint still draws shaded after many other paints were registered since it was made, as per-draw Effect paints do over a long run of frames.
func TestRenderOpsShadesCachedColorMatrixAfterManyPaints(t *testing.T) {
	if !hasShaderCompiler {
		t.Skip("needs the shader compiler")
	}
	prog, err := core.CompileShader("package main\n\nfunc Fragment(dst vec4, pos vec2) vec4 {\n\treturn vec4(0, 1, 0, 1)\n}\n")
	if err != nil {
		t.Fatal(err)
	}
	atlas, f := whiteAtlas(1, 1)
	s := sprite.NewSprite(f)
	m := sprite.Invert()
	b := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&s}, ColorMatrix: &m}
	b.Draw(core.NewDrawing(nil))
	for range 5000 {
		shaderref.Register(prog.Paint(nil), func(src image.Image) *image.RGBA { return image.NewRGBA(src.Bounds()) })
	}
	d := core.NewDrawing(nil)
	b.Draw(d)
	img, rep := softraster.RenderOpsReport(1, 1, d, softraster.Options{})
	if len(rep.Unshaded) != 0 {
		t.Errorf("Unshaded = %v, want none", rep.Unshaded)
	}
	if got, want := img.RGBAAt(0, 0), (color.RGBA{0, 0, 0, 255}); got != want {
		t.Errorf("pixel (0, 0) = %v, want %v", got, want)
	}
}
