package softraster

import (
	"image"

	"github.com/nsgo-dev/nsgo-game/internal/shaderref"
	"github.com/nsgo-dev/nsgo/core"
)

// A program that links softraster may render what sprite shades, so sprite records the CPU references of the paints it makes from then on.
func init() { shaderref.Enable() }

// Report says what RenderOpsReport drew other than as the drawing records it.
type Report struct {
	// Unshaded counts, by DrawKind name, the ops shaded by a program it has no CPU reference for: a DrawImage, DrawAtlas or DrawVertices under Drawing.SetShader, drawn unshaded, and a DrawShader, not drawn, as a platform without canvas shading draws them.
	Unshaded map[string]int
}

func (r *Report) unshaded(k core.DrawKind) {
	if r == nil {
		return
	}
	if r.Unshaded == nil {
		r.Unshaded = make(map[string]int)
	}
	r.Unshaded[k.String()]++
}

// shadeKey names an image shaded with a paint within one drawing.
type shadeKey struct {
	paint core.ShaderPaint
	src   *core.ImageSource
}

// shaded is an image as a paint draws it, with the offset that maps the source image's pixel coordinates to its own.
type shaded struct {
	img   *image.RGBA
	shift image.Point
}

// shadeImage returns img as the CPU reference of paint draws it, or false when paint has none.
func shadeImage(paint core.ShaderPaint, img image.Image) (shaded, bool) {
	fn, ok := shaderref.Lookup(paint)
	if !ok {
		return shaded{}, false
	}
	out := fn(img)
	if out == nil {
		out = image.NewRGBA(img.Bounds())
	}
	return shaded{img: out, shift: img.Bounds().Min.Sub(out.Rect.Min)}, true
}

// cropRGBA returns the part of img inside r, transparent where img does not reach, with r as its bounds.
func cropRGBA(img *image.RGBA, r image.Rectangle) *image.RGBA {
	if r.In(img.Rect) {
		return img.SubImage(r).(*image.RGBA)
	}
	out := image.NewRGBA(r)
	in := r.Intersect(img.Rect)
	for y := in.Min.Y; y < in.Max.Y; y++ {
		copy(out.Pix[out.PixOffset(in.Min.X, y):out.PixOffset(in.Max.X, y)], img.Pix[img.PixOffset(in.Min.X, y):img.PixOffset(in.Max.X, y)])
	}
	return out
}
