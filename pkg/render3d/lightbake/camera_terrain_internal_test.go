package lightbake

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// patternImage returns an n x n image whose texel (x, y) is f(x, y).
func patternImage(n int, f func(x, y int) color.NRGBA) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	for y := range n {
		for x := range n {
			img.SetNRGBA(x, y, f(x, y))
		}
	}
	return img
}

// TestTerrainShadingMatchesReferenceMacroAndStochastic checks that RenderCamera's terrain shading feeds EvaluateTerrainMaterial the same stochastic anti-tiled layer samples, distance-blended macro samples and macro variation the terrain shader reads, by comparing it with the reference sampling the material's images itself.
func TestTerrainShadingMatchesReferenceMacroAndStochastic(t *testing.T) {
	layer := render3d.DefaultTerrainLayer("rock")
	layer.AlbedoImage = patternImage(8, func(x, y int) color.NRGBA {
		return color.NRGBA{R: uint8(x * 32), G: uint8(255 - y*32), B: uint8((x + y) * 16), A: 255}
	})
	layer.NormalImage = patternImage(8, func(x, y int) color.NRGBA {
		return color.NRGBA{R: uint8(96 + x*8), G: uint8(160 - y*8), B: 230, A: 255}
	})
	layer.UVScale = math3d.Vec2{X: 3, Y: 3}
	layer.StochasticAntiTiling = true
	layer.StochasticScale = 2
	mat := render3d.TerrainMaterial{
		Layers:    []render3d.TerrainLayer{layer},
		SplatMap0: patternImage(1, func(int, int) color.NRGBA { return color.NRGBA{R: 255, A: 255} }),
		Macro: render3d.TerrainMacro{
			Enabled:          true,
			StartDistance:    10,
			EndDistance:      50,
			BlendWeight:      0.8,
			VariationUVScale: math3d.Vec2{X: 2, Y: 2},
			VariationAlbedoImage: patternImage(4, func(x, y int) color.NRGBA {
				return color.NRGBA{R: uint8(40 + x*50), G: uint8(60 + y*40), B: 90, A: 255}
			}),
			VariationNormalImage: patternImage(4, func(x, y int) color.NRGBA {
				return color.NRGBA{R: uint8(80 + x*30), G: uint8(170 - y*25), B: 220, A: 255}
			}),
			VariationStrength: 0.7,
		},
	}
	// One flat triangle spanning 1/64 of the terrain UV per world unit, so its UV-derived tangent frame is +X and -Z.
	tri := &bvhTriangle{
		e1: math3d.Vec3{X: 1}, e2: math3d.Vec3{Z: 1},
		uv1: math3d.Vec2{X: 1.0 / 64}, uv2: math3d.Vec2{Y: 1.0 / 64},
	}
	tangent, bitangent := math3d.Vec3{X: 64}, math3d.Vec3{Z: -64}

	for _, camY := range []float32{3, 80} { // inside and beyond the macro blend range
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 20, Y: camY, Z: 20}, 1, 1, 0.1, 1000)
		ts := newTerrainShading(mat, cam, map[cameraTexKey]*rgbaTexture{})
		for _, uv := range []math3d.Vec2{{X: 0.13, Y: 0.71}, {X: 0.42, Y: 0.37}, {X: 0.88, Y: 0.05}, {X: 0.61, Y: 0.93}} {
			pos := math3d.Vec3{X: uv.X * 64, Z: uv.Y * 64}
			hit := &Hit{Pos: pos, Normal: math3d.Vec3Up(), FaceNormal: math3d.Vec3Up(), UV0: uv}
			r := Ray{Origin: cam.Pos, Dir: pos.Sub(cam.Pos).Norm()}
			var sp shadingPoint
			ts.shade(&sp, hit, tri, r)

			dist := cam.Pos.Sub(pos).Len()
			want := render3d.EvaluateTerrainMaterial(render3d.TerrainEvalInput{
				Material:               mat,
				Splat0:                 [4]float32{1, 0, 0, 0},
				WorldPos:               pos,
				Normal:                 math3d.Vec3Up(),
				Tangent:                tangent,
				Bitangent:              bitangent,
				UV:                     uv,
				CameraDistance:         dist,
				SampleMaterialTextures: true,
			})
			if !(camY <= 50) && want.MacroFactor == 0 {
				t.Fatalf("camera at distance %v: macro factor 0, want the far camera to blend macro samples", dist)
			}
			const eps = 2e-3
			for c, pair := range [][2]float32{{sp.base.X, want.BaseColor.X}, {sp.base.Y, want.BaseColor.Y}, {sp.base.Z, want.BaseColor.Z}} {
				if !(math.Abs(float64(pair[0]-pair[1])) <= eps) {
					t.Errorf("camY %v uv %v: base color channel %d = %v, want %v (base %v, want %v)", camY, uv, c, pair[0], pair[1], sp.base, want.BaseColor)
				}
			}
			// shade keeps a blended normal only where it faces the ray.
			if d := sp.n.Sub(want.Normal).Len(); !(want.Normal.Dot(r.Dir) >= 0) && !(d <= eps) {
				t.Errorf("camY %v uv %v: normal = %v, want %v", camY, uv, sp.n, want.Normal)
			}
		}
	}
}
