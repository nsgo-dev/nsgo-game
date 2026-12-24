package lightbake

import (
	"fmt"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// TestRealtimeSpecularLayerMatchesBSDF checks that render3d.EvaluatePBRSpecularLayer, the CPU reference of the real-time specular layer, shades a material with KHR_materials_specular or KHR_materials_iridescence as the path tracer's BSDF does, over views and lights from normal to grazing.
func TestRealtimeSpecularLayerMatchesBSDF(t *testing.T) {
	plastic := Material{BaseColor: math3d.Vec3{X: 0.7, Y: 0.25, Z: 0.2}, Roughness: 0.35, IOR: 1.5}
	gold := Material{BaseColor: math3d.Vec3{X: 1, Y: 0.78, Z: 0.34}, Metallic: 1, Roughness: 0.3}
	half := Material{BaseColor: math3d.Vec3{X: 0.4, Y: 0.6, Z: 0.8}, Metallic: 0.5, Roughness: 0.5, IOR: 1.8}
	coated := plastic
	coated.Clearcoat, coated.ClearcoatRoughness = 0.8, 0.2
	velvet := Material{BaseColor: math3d.Vec3{X: 0.5, Y: 0.6, Z: 0.7}, Roughness: 0.5, IOR: 1.45, Sheen: render3d.SheenFeature{Color: [3]float32{0.6, 0.5, 0.7}, Roughness: 0.4}}
	film := func(factor, ior, thickness float32) MaterialIridescence {
		return MaterialIridescence{Factor: factor, IOR: ior, ThicknessMaximum: thickness}
	}
	for _, c := range []struct {
		name string
		mat  Material
		spec MaterialSpecular
		ir   MaterialIridescence
	}{
		{"tinted", plastic, specular(0.6, 1, 0.4, 2), MaterialIridescence{}},
		{"no specular", plastic, specular(0, 1, 1, 1), MaterialIridescence{}},
		{"tinted half metal", half, specular(0.5, 0.3, 1, 0.6), MaterialIridescence{}},
		{"film", plastic, MaterialSpecular{}, film(1, 1.3, 400)},
		{"film metal", gold, MaterialSpecular{}, film(0.7, 1.8, 250)},
		{"film half metal", half, specular(0.8, 1, 0.7, 0.5), film(0.6, 1.2, 700)},
		{"coated tint and film", coated, specular(0.8, 0.5, 1, 1), film(0.5, 1.4, 600)},
		{"sheen and film", velvet, MaterialSpecular{}, film(0.6, 1.5, 520)},
	} {
		m := c.mat
		m.Specular, m.Iridescence = c.spec, c.ir
		layer := render3d.DefaultSpecularLayer()
		if c.spec.Enabled {
			layer.SpecularFactor, layer.SpecularColor = c.spec.Factor, [3]float32{c.spec.Color.X, c.spec.Color.Y, c.spec.Color.Z}
		}
		layer.IridescenceFactor, layer.IridescenceIOR, layer.IridescenceThickness = c.ir.Factor, c.ir.IOR, c.ir.ThicknessMaximum
		n := math3d.Vec3{Z: 1}
		for vi, v := range []math3d.Vec3{{Z: 1}, {X: 0.5, Z: 1}, {X: 2, Y: 0.3, Z: 1}, {X: -4, Z: 1}} {
			v = v.Norm()
			s := newSurface(&m, m.BaseColor, v.Dot(n))
			for li, l := range []math3d.Vec3{{X: 0.1, Z: 1}, {X: -0.5, Y: 0.4, Z: 1}, {X: 1.5, Y: -1, Z: 1}} {
				l = l.Norm()
				t.Run(fmt.Sprintf("%s/v%d/l%d", c.name, vi, li), func(t *testing.T) {
					want := s.evalReflect(n, v, l)
					got := render3d.EvaluatePBRSpecularLayer(n, v, l, s.pbr, layer)
					if !got.ApproxEqual(want, 1e-4*max(1, want.Len())) {
						t.Fatalf("EvaluatePBRSpecularLayer = %v, lightbake BSDF %v", got, want)
					}
				})
			}
		}
	}
}
