package sceneformat

import (
	"image"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/softraster"
	"github.com/nsgo-dev/nsgo/core"
)

// defaultRenderBackground fills behind a scene that sets no background in RenderBuilt.
var defaultRenderBackground = core.RGB(0x10141f)

// RenderBuilt draws a built 2D scene into a width by height RGBA image with softraster.RenderRGBA, the way store captures and agents' headless renders do. A scene with a virtual size is scaled uniformly to fit and centered, letterboxed over its background color; a scene without one draws at one pixel per point from the top left. A scene that sets no background, or a nil built, fills with 0x10141f. It refuses the sizes softraster.RenderRGBA refuses. It draws only the 2D layers; a scene for which SceneDoc.Has3D reports true needs the 3D renderer for its 3D objects.
func RenderBuilt(built *BuiltScene, width, height int) (*image.RGBA, error) {
	bg := defaultRenderBackground
	if built != nil && built.HasBackground {
		bg = built.BackgroundColor
	}
	var d core.Drawing
	if built != nil {
		var vw, vh float32
		if built.Doc != nil {
			vw, vh = built.Doc.VirtualWidth, built.Doc.VirtualHeight
		}
		if vw > 0 && vh > 0 {
			sx := float64(width) / float64(vw)
			sy := float64(height) / float64(vh)
			scale := math.Min(sx, sy)
			ox := (float64(width) - float64(vw)*scale) * 0.5
			oy := (float64(height) - float64(vh)*scale) * 0.5
			d.Save().Translate(float32(ox), float32(oy)).Scale(float32(scale), float32(scale))
			built.Draw(&d)
			d.Restore()
		} else {
			built.Draw(&d)
		}
	}
	return softraster.RenderRGBA(&d, width, height, bg)
}
