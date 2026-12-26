package scenemodel_test

import (
	"image"
	"image/color"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// TestTurnedNormalMapDrawsTheSameOnBothPipelines draws a grid's normal map through a transform on the standard pipeline and, with a white alpha map, on the surface-map one, which must light it the same (#5171).
func TestTurnedNormalMapDrawsTheSameOnBothPipelines(t *testing.T) {
	for name, transform := range map[string]*gltf.TextureTransform{
		"plain":    nil,
		"turned":   {Rotation: 1.1, Scale: [2]float32{1, 1}},
		"mirrored": {Rotation: 0.4, Scale: [2]float32{-1.5, 0.8}},
	} {
		for set := range 2 {
			s := uvSetScene{maps: "n", set: set, transform: transform, noCoat: true, noBlocker: true, noShadows: true}
			standard := s.render(t)
			built, part := s.build(t)
			white := image.NewNRGBA(image.Rect(0, 0, 1, 1))
			white.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
			part.Material.AlphaMap = &scenemodel.Texture{Image: white}
			if n := pixelsDiffer(standard, renderUVSetScene(t, built, s.kind), 8); n > 20 {
				t.Errorf("%s on set %d: %d pixels differ between the pipelines", name, set, n)
			}
		}
	}
}
