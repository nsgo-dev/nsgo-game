package lightbake

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
)

// TestRenderCameraLobeMapsMatchShadePoint checks a plane under one directional light against render3d.ShadePoint with its sheen and subsurface scaled as their maps scale them: sheen color by RGB and roughness by alpha, subsurface amount by alpha and color by RGB, and a solid subsurface's radius by green, which at 0 makes it thin and lets the light below the plane through.
func TestRenderCameraLobeMapsMatchShadePoint(t *testing.T) {
	const intensity = 3
	view := math3d.Vec3{X: 0.5, Y: 0.3, Z: 1}.Norm()
	cam := scene3d.NewOrthographicCamera(view.Scale(5), 1, 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	solidImg := func(c color.NRGBA) image.Image {
		img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
		for i := 0; i < len(img.Pix); i += 4 {
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
		}
		return img
	}
	lin := func(v uint8) float32 { return render3d.SRGBToLinearChannel(float32(v) / 255) }
	base := math3d.Vec3{X: 0.8, Y: 0.5, Z: 0.3}
	sheen := render3d.SheenFeature{Color: [3]float32{0.9, 0.7, 0.8}, Roughness: 0.6}
	solid := render3d.SubsurfaceFeature{Amount: 0.8, Color: [3]float32{1, 1, 1}, Radius: 0.05}
	tint := color.NRGBA{R: 255, G: 90, B: 40, A: 255}
	for _, tc := range []struct {
		name  string
		mat   Material
		want  func(*render3d.PBRMaterial)
		theta float64
	}{
		{"sheen", Material{BaseColor: base, Roughness: 0.7, Sheen: sheen, SheenColorTexture: solidImg(tint), SheenRoughnessTexture: solidImg(color.NRGBA{A: 128})}, func(m *render3d.PBRMaterial) {
			m.Sheen.Color = [3]float32{sheen.Color[0] * lin(tint.R), sheen.Color[1] * lin(tint.G), sheen.Color[2] * lin(tint.B)}
			m.Sheen.Roughness = sheen.Roughness * 128 / 255
		}, 1.1},
		{"subsurface past terminator", Material{BaseColor: base, Roughness: 0.7, Subsurface: solid, SubsurfaceTexture: solidImg(color.NRGBA{A: 128}), SubsurfaceColorTexture: solidImg(tint), ThicknessTexture: solidImg(color.NRGBA{G: 255, A: 255})}, func(m *render3d.PBRMaterial) {
			m.Subsurface.Amount = solid.Amount * 128 / 255
			m.Subsurface.Color = [3]float32{lin(tint.R), lin(tint.G), lin(tint.B)}
		}, 1.8},
		{"zero thickness through the back", Material{BaseColor: base, Roughness: 0.7, Subsurface: solid, ThicknessTexture: solidImg(color.NRGBA{R: 255, B: 255, A: 255})}, func(m *render3d.PBRMaterial) {
			m.Subsurface.Radius = 0
		}, 2.4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			toLight := math3d.Vec3{X: -float32(math.Sin(tc.theta)), Z: float32(math.Cos(tc.theta))}
			scene := &Scene{
				Meshes: []StaticMesh{{Object: "plane", Mesh: cameraQuad(10), World: math3d.Mat4Identity(), Material: tc.mat}},
				Lights: []StaticLight{{Kind: LightDirectional, Direction: toLight.Scale(-1), Color: math3d.Vec3One(), Intensity: intensity}},
			}
			img, err := renderSceneCamera(scene, cam, CameraRenderOptions{Width: 4, Height: 4, Samples: 4, DirectOnly: true})
			if err != nil {
				t.Fatal(err)
			}
			pbr := render3d.PBRMaterial{BaseColor: tc.mat.BaseColor, Roughness: tc.mat.Roughness, Sheen: tc.mat.Sheen, Subsurface: tc.mat.Subsurface}
			unmapped := render3d.ShadePoint(math3d.Vec3{}, math3d.Vec3{Z: 1}, view, pbr, render3d.LightRig{Directional: []render3d.DirectionalLight{{Direction: toLight.Scale(-1), Color: math3d.Vec3One(), Intensity: intensity}}})
			tc.want(&pbr)
			rig := render3d.LightRig{Directional: []render3d.DirectionalLight{{Direction: toLight.Scale(-1), Color: math3d.Vec3One(), Intensity: intensity}}}
			want := render3d.ShadePoint(math3d.Vec3{}, math3d.Vec3{Z: 1}, view, pbr, rig)
			if !(want.X > 1e-3) {
				t.Fatalf("ShadePoint = %v, want a lit surface", want)
			}
			if relErr(want.X, unmapped.X) < 0.02 && relErr(want.Y, unmapped.Y) < 0.02 && relErr(want.Z, unmapped.Z) < 0.02 {
				t.Fatalf("the maps change ShadePoint only from %v to %v", unmapped, want)
			}
			for i, c := range img.Pix {
				if relErr(c.X, want.X) > 1e-4 || relErr(c.Y, want.Y) > 1e-4 || relErr(c.Z, want.Z) > 1e-4 {
					t.Fatalf("pixel %d = %v, want ShadePoint's %v", i, c, want)
				}
			}
		})
	}
}
