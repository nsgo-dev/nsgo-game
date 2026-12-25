package scenemodel_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
)

// TestTurnedNormalMapDrawsTheSameOnBothPipelines draws a grid's normal map through a transform on the standard pipeline and, with an occlusion map of strength 0 read through another transform, on the surface-map one, which must light it the same (#5171).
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
			part.Material.OcclusionTexture, part.Material.OcclusionStrength = part.Material.NormalTexture, 0
			part.Material.SlotUVs.Occlusion.Transform.Offset[0] = 0.5
			if n := pixelsDiffer(standard, renderUVSetScene(t, built, s.kind), 8); n > 20 {
				t.Errorf("%s on set %d: %d pixels differ between the pipelines", name, set, n)
			}
		}
	}
}
