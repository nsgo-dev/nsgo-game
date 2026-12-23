package scenemodel

import (
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// TestPartMorphCachedFollowsReplacedUVsAndColors checks that partMorphCached, which Renderer.poseSkinnedPart calls every frame with the part's morphBaseCache, rebuilds the morph base when a part's Mesh.UVs and VertexColors are replaced or edited in place after it was first posed while its positions and normals stay the same, at zero and non-zero initial weights: posing the result at its initial weights must give the part's current sets back (#5003).
func TestPartMorphCachedFollowsReplacedUVsAndColors(t *testing.T) {
	baseUVs := []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 0.5, Y: 1}}
	uvDeltas := []math3d.Vec2{{X: 0.5}, {X: 0.5, Y: 0.25}, {X: 0.5, Y: -0.5}}
	baseColors := []math3d.Vec4{{X: 0.9, Y: 0.8, Z: 0.7, W: 1}, {X: 0.9, Y: 0.8, Z: 0.7, W: 1}, {X: 0.9, Y: 0.8, Z: 0.7, W: 1}}
	colorDeltas := []math3d.Vec4{{X: -0.5, Z: -0.25}, {X: -0.5, Z: -0.25}, {X: -0.5, Z: -0.25}}
	for _, w := range []float32{0, 0.5} {
		t.Run(fmt.Sprintf("weight=%v", w), func(t *testing.T) {
			base := render3d.Mesh{
				Positions: []math3d.Vec3{{X: -1}, {X: 1}, {Y: 1}},
				Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
				UVs:       baseUVs,
			}
			mm, _, err := newMorphMesh(base, baseColors, []MorphTarget{{
				Name:      "flash",
				Positions: make([]math3d.Vec3, 3),
				TexCoords: [][]math3d.Vec2{uvDeltas},
				Colors:    [][]math3d.Vec4{colorDeltas},
			}}, "test")
			if err != nil {
				t.Fatal(err)
			}
			mm.Weights = []float32{w}
			// As Build leaves a glTF part: Mesh and VertexColors hold the shape at the initial weights.
			p := &Part{Mesh: base, VertexColors: baseColors}
			if w != 0 {
				p.Mesh.UVs = render3d.MorphTexCoords(nil, baseUVs, 0, mm.Targets, mm.Weights)
				p.VertexColors = render3d.MorphColors(nil, baseColors, 0, mm.Targets, mm.Weights)
			}
			p.Mesh.LinearColors = p.VertexColors
			p.morph = mm

			var cache morphBaseCache
			check := func(stage string) {
				t.Helper()
				got := partMorphCached(p, &cache)
				uvs := render3d.MorphTexCoords(nil, got.Base.UVs, 0, got.Targets, got.Weights)
				colors := render3d.MorphColors(nil, got.Base.LinearColors, 0, got.Targets, got.Weights)
				if !near2(uvs, p.Mesh.UVs) || !near4(colors, p.VertexColors) {
					t.Fatalf("%s: posed at the initial weights, UVs %v colors %v; want the part's UVs %v colors %v", stage, uvs, colors, p.Mesh.UVs, p.VertexColors)
				}
				if want := partMorph(p); !near2(got.Base.UVs, want.Base.UVs) || !near4(got.Base.LinearColors, want.Base.LinearColors) {
					t.Fatalf("%s: cached base UVs %v colors %v, uncached %v %v", stage, got.Base.UVs, got.Base.LinearColors, want.Base.UVs, want.Base.LinearColors)
				}
			}
			check("built")

			p.Mesh.UVs = []math3d.Vec2{{X: 0.25, Y: 0.25}, {X: 0.75, Y: 0.25}, {X: 0.5, Y: 0.75}}
			p.VertexColors = []math3d.Vec4{{X: 0.6, Y: 0.5, Z: 0.4, W: 1}, {X: 0.7, Y: 0.5, Z: 0.4, W: 1}, {X: 0.8, Y: 0.5, Z: 0.4, W: 1}}
			p.Mesh.LinearColors = p.VertexColors
			check("replaced")

			p.Mesh.UVs[1].X = 0.9
			p.VertexColors[2].Y = 0.1
			check("edited in place")

			if !slices.Equal(p.Mesh.Positions, base.Positions) {
				t.Fatal("posing changed the part's positions")
			}
		})
	}
}

func near2(a, b []math3d.Vec2) bool {
	return slices.EqualFunc(a, b, func(x, y math3d.Vec2) bool {
		return math.Abs(float64(x.X-y.X)) < 1e-5 && math.Abs(float64(x.Y-y.Y)) < 1e-5
	})
}

func near4(a, b []math3d.Vec4) bool {
	return slices.EqualFunc(a, b, func(x, y math3d.Vec4) bool {
		return math.Abs(float64(x.X-y.X)) < 1e-5 && math.Abs(float64(x.Y-y.Y)) < 1e-5 && math.Abs(float64(x.Z-y.Z)) < 1e-5 && math.Abs(float64(x.W-y.W)) < 1e-5
	})
}
