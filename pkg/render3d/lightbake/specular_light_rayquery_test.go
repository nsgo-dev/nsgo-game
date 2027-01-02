package lightbake

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// TestRayQueryCameraSpecularCut holds paths to the CPU tracer where lights leave out some or all of their specular reflection: by light sampling, by rays that reach the light's shape off a surface, through glass and past a mirror.
func TestRayQueryCameraSpecularCut(t *testing.T) {
	white := math3d.Vec3One()
	for name, ball := range map[string]Material{
		"mirror": {BaseColor: white, Metallic: 1, Roughness: 0.1},
		"glass":  {BaseColor: white, Roughness: 0.05, Transmission: 1},
		"coated": {BaseColor: math3d.Vec3{X: 0.6, Y: 0.1, Z: 0.1}, Roughness: 0.5, Clearcoat: 1, ClearcoatRoughness: 0.1},
	} {
		for guides, passes := range map[string]CameraPasses{"": 0, "_with_guides": PassDenoise} {
			t.Run(name+guides, func(t *testing.T) {
				t.Parallel()
				scene := cameraParityScene(t, ball)
				scene.Lights[0].SpecularCut, scene.Lights[1].SpecularCut, scene.Lights[2].SpecularCut = 0.5, 1, 1
				scene.Lights[1].Radius = 0.3
				checkCameraParity(t, scene, func(o *CameraRenderOptions) { o.Passes = passes })
			})
		}
	}
}

// TestSpecularCutEstimatorsAgree checks that a light with a shape gives a surface the same without its specular reflection whether light sampling finds it or sampled rays do: a rough surface's mean must not depend on the bounces that bring such rays.
func TestSpecularCutEstimatorsAgree(t *testing.T) {
	const w, h = 8, 8
	for name, light := range linkLights() {
		if !light.hasExtent() {
			continue
		}
		for matName, mat := range map[string]Material{"glossy": {BaseColor: math3d.Vec3One().Scale(0.5), Roughness: 0.3}, "matte": matteWhite, "black": {Roughness: 0.3}} {
			light.SpecularCut = 1
			scene := &Scene{Meshes: []StaticMesh{{Object: "tile", Mesh: cameraQuad(1), World: math3d.Mat4Identity(), Material: mat}}, Lights: []StaticLight{light}}
			mean := func(bounces int) float64 {
				return meanY(renderShape(t, scene, stripCamera(0, 1, 1, 1), CameraRenderOptions{Width: w, Height: h, Samples: 512, Bounces: bounces, DirectOnly: bounces == 0}))
			}
			alone, both := mean(0), mean(1)
			if matName == "black" {
				if alone != 0 || both != 0 {
					t.Errorf("%s on %s: %v and %v, want 0", name, matName, alone, both)
				}
			} else if !(math.Abs(both-alone) <= 0.03*alone) || alone == 0 {
				t.Errorf("%s on %s: light sampling alone gives %v, with sampled rays %v", name, matName, alone, both)
			}
		}
	}
}

// TestSpecularCutOutOfRange checks that a light takes no SpecularCut outside 0..1.
func TestSpecularCutOutOfRange(t *testing.T) {
	for _, cut := range []float32{-0.1, 1.1} {
		if validateLights([]StaticLight{{SpecularCut: cut}}) == nil {
			t.Errorf("specular cut %v is accepted", cut)
		}
	}
}
